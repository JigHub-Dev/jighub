package oauthsrv

import (
	"context"
	"time"
)

const (
	// esperaDeCorte es lo más que se aguarda a que salga un corte recién apuntado antes de firmar de todos modos. Pasado ese
	// tiempo desde que se apuntó tampoco se le espera: jigd no lo está recibiendo.
	esperaDeCorte = 3 * time.Second
	miraDeCorte   = 50 * time.Millisecond
)

// cortesDeLaSesion dice, para la cuenta del token de refresco $1, si hay algo apuntado por mandar a jigd y si algo se mandó
// hace menos de un segundo. Un apunte sin cuenta es de un proyecto o de varios: cuenta para todas.
const cortesDeLaSesion = `SELECT coalesce(bool_or(c.hecho IS NULL), false), coalesce(bool_or(c.hecho IS NOT NULL), false)
FROM jigd_cortes c
WHERE (c.sub IS NULL OR c.sub = (SELECT CASE WHEN g.runner_id IS NULL THEN u.handle ELSE 'runner:' || g.runner_id END
	FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id JOIN users u ON u.id = g.user_id WHERE t.token_hash = $1))
  AND ((c.hecho IS NULL AND c.creado >= now() - interval '5 seconds') OR c.hecho >= now() - interval '1 second')`

// trasElCorte espera, antes de renovar una sesión de máquina, a que esté mandado lo apuntado para su cuenta y a que empiece el
// segundo siguiente: `iat` y el corte van en segundos enteros, y lo firmado en el segundo de un corte nace sin valor. Solo
// retrasa la firma. No toma filas: se llama antes de la transacción.
func (s *Service) trasElCorte(ctx context.Context, refresh []byte) error {
	if s.Devices == nil {
		return nil
	}
	limite := time.Now().Add(esperaDeCorte)
	for {
		var porMandar, reciente bool
		if err := s.pool.QueryRow(ctx, cortesDeLaSesion, refresh).Scan(&porMandar, &reciente); err != nil {
			return err
		}
		if !porMandar && !reciente {
			return nil
		}
		if !porMandar || !time.Now().Before(limite) {
			_, from := s.Devices.NextSecond(ctx)
			return s.Devices.Reach(ctx, from)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(miraDeCorte):
		}
	}
}

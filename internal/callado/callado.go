// Package callado es la regla del proyecto en «Silenciado»: de él solo le llegan a la persona las menciones. Lo que es de su
// cuenta no es un aviso del proyecto y llega igual. Los avisos se escriben como siempre (lo que espera por ella se sigue
// viendo en Inicio y en «Espera por mí») y la regla se aplica al salir hacia la persona: la bandeja, el contador y la API
// (internal/tapado), el correo (internal/notify), el teléfono (internal/push) y los resúmenes (internal/web).
//
// Un tipo de aviso nuevo queda callado sin tocar nada.
package callado

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/store"
)

// pasan son los tipos, de notifications y de conv_notices, que llegan desde un proyecto silenciado.
var pasan = map[string]bool{
	// Menciones.
	"mencion": true, "mention": true,
	// Lo de la cuenta: seguridad, claves y credenciales, accesos.
	"seguridad": true, "clave": true, "caducidad": true, "acceso": true,
	// Lo que se hizo con la cuenta o con lo que escribió: moderación y la petición de eliminar un texto suyo.
	"sancion": true, "apelacion-resuelta": true, "bloqueo-org": true,
	"retirada": true, "retirada-resuelta": true, "reporte-revisado": true, "purge_request": true,
}

// Reader lee las suscripciones de una persona.
type Reader interface {
	ListUserSubscriptions(ctx context.Context, userID uuid.UUID) ([]store.ProjectSubscription, error)
}

// Set son los proyectos que una persona tiene en «Silenciado».
type Set map[uuid.UUID]bool

// Projects lee los de user. Dentro de una petición web se pregunta una vez.
func Projects(ctx context.Context, q Reader, user uuid.UUID) (Set, error) {
	return db.Once(ctx, "callado.Projects", user, func() (Set, error) {
		rows, err := q.ListUserSubscriptions(ctx, user)
		if err != nil {
			return nil, err
		}
		out := Set{}
		for _, r := range rows {
			if r.Level == "silencio" {
				out[r.ProjectID] = true
			}
		}
		return out, nil
	})
}

// Mutes dice si el aviso de ese tipo y proyecto se calla. Lo que no es de un proyecto no se calla nunca.
func (s Set) Mutes(project *uuid.UUID, kind string) bool {
	return project != nil && s[*project] && !pasan[kind]
}

// most es hasta cuántas filas se piden para completar una lista de la que se quitó algo.
const most = 20000

// more es el tope de la vez siguiente.
func more(n int32) int32 { return int32(min(int64(n)*8, most)) }

// List son hasta limit filas de fetch sin las calladas. Si al quitarlas faltan y había más, pide más: un proyecto
// silenciado con mucho movimiento no esconde lo de los demás.
func List[T any](ctx context.Context, q Reader, user uuid.UUID, limit int32, fetch func(int32) ([]T, error), of func(T) (*uuid.UUID, string)) ([]T, error) {
	rows, err := fetch(limit)
	if err != nil || len(rows) == 0 {
		return rows, err
	}
	muted, err := Projects(ctx, q, user)
	if err != nil {
		return nil, err
	}
	if len(muted) == 0 {
		return rows, nil
	}
	for n := limit; ; {
		full := len(rows) >= int(n)
		kept := slices.DeleteFunc(rows, func(r T) bool { return muted.Mutes(of(r)) })
		if len(kept) >= int(limit) {
			return kept[:limit], nil
		}
		if !full || n >= most {
			return kept, nil
		}
		n = more(n)
		if rows, err = fetch(n); err != nil {
			return nil, err
		}
	}
}

// Counts es el contador de avisos sin ver sin lo callado. tope es cuántas filas mira fetch de cada fuente (la bandeja y la
// conversación): si una llegó al tope y parte era callada, mira más. Cada fila ya dice si su proyecto está silenciado: el
// contador sale en todas las páginas y no pide las suscripciones aparte.
func Counts(tope int32, fetch func(int32) ([]store.PendingForBadgeRow, error)) ([]store.PendingForBadgeRow, error) {
	rows, err := fetch(tope)
	if err != nil {
		return nil, err
	}
	for n := tope; ; n = more(n) {
		var seen, conv int64
		for _, r := range rows {
			if r.DeConv {
				conv += r.Total
			} else {
				seen += r.Total
			}
		}
		before := len(rows)
		rows = slices.DeleteFunc(rows, func(r store.PendingForBadgeRow) bool {
			return r.Silenced && r.ProjectID != nil && !pasan[r.Kind]
		})
		if len(rows) == before || n >= most || seen < int64(n) && conv < int64(n) {
			return rows, nil
		}
		if rows, err = fetch(more(n)); err != nil {
			return nil, err
		}
	}
}

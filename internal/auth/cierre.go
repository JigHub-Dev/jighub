package auth

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/store"
)

// Closed cuenta lo que se cortó de una vez.
type Closed struct{ Sessions, Tokens, Apps int64 }

// CloseAccess es la salida de emergencia tras un incidente: cierra las sesiones web de una cuenta y de los agentes a su cargo (o
// de todas, con user == uuid.Nil). Con tokens revoca además sus tokens de la API y lo concedido a aplicaciones y terminales,
// también lo que estaba a medio conceder. No quita ninguna forma de entrar: la persona vuelve con su passkey, GitHub o Google.
func (s *Service) CloseAccess(ctx context.Context, user uuid.UUID, tokens bool) (c Closed, err error) {
	var who *uuid.UUID
	if user != uuid.Nil {
		who = &user
	}
	const cuentas = `(SELECT id FROM users WHERE $1::uuid IS NULL OR id = $1 OR responsible_user_id = $1)`
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		run := func(sql string) (int64, error) {
			tag, err := tx.Exec(ctx, sql, who)
			return tag.RowsAffected(), err
		}
		if c.Sessions, err = run(`DELETE FROM sessions WHERE user_id IN ` + cuentas); err != nil {
			return err
		}
		if tokens {
			if c.Tokens, err = run(`UPDATE api_tokens SET revoked_at = now() WHERE revoked_at IS NULL AND expires_at > now() AND user_id IN ` + cuentas); err != nil {
				return err
			}
			const concedido = ` AND (user_id IN ` + cuentas + ` OR approved_by IN ` + cuentas + `)`
			// Los tokens antes que la concesión: la condición mira las filas sin revocar.
			if _, err = run(`UPDATE oauth_tokens SET revoked_at = now() WHERE revoked_at IS NULL AND grant_id IN (SELECT id FROM oauth_grants WHERE true` + concedido + `)`); err != nil {
				return err
			}
			if c.Apps, err = run(`UPDATE oauth_grants SET revoked_at = now() WHERE revoked_at IS NULL` + concedido); err != nil {
				return err
			}
			if _, err = run(`DELETE FROM oauth_codes WHERE user_id IN ` + cuentas); err != nil {
				return err
			}
			if _, err = run(`UPDATE device_codes SET state = 'denied' WHERE state = 'approved' AND decided_by IN ` + cuentas); err != nil {
				return err
			}
		}
		kind, id := "instance", ""
		if who != nil {
			kind, id = "user", user.String()
		}
		return audit.Write(ctx, store.New(tx), audit.Event{ActorKind: "person", Action: audit.AccessClosed, ResourceKind: kind, ResourceID: id,
			Detail: map[string]any{"por": "administración del servidor", "sesiones": c.Sessions, "tokens": c.Tokens, "aplicaciones": c.Apps}})
	})
	return c, err
}

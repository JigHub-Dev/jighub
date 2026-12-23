// Package cuentas es la revisión de accesos de la instalación: quién puede entrar y con qué. Lo usan «jighub admin cuentas»,
// /admin, la API, MCP y jh. No lleva correos ni nombres completos.
package cuentas

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/rls"
)

// Filtro acota la lista.
type Filtro struct {
	Administran, SinSegundoPaso bool
	SinActividad                int // días; 0: sin filtrar
}

// Cuenta es una fila de la revisión.
type Cuenta struct {
	Usuario, Tipo                      string
	Administra, Desactivada, Totp      bool
	Passkeys, Entradas, Sesiones, Keys int64
	Actividad                          *time.Time // lo último visto: sesión, token, passkey, aplicación (jig, MCP) o entrada
}

// MaxDias es el filtro de inactividad más largo que se admite.
const MaxDias = 36500

// Listar devuelve las cuentas que no se han borrado, por nombre de usuario.
func Listar(ctx context.Context, pool *pgxpool.Pool, f Filtro, ahora time.Time) ([]Cuenta, error) {
	ctx = rls.Maintenance(ctx, "revisión de accesos de la instalación")
	rows, err := pool.Query(ctx, `SELECT handle, kind, is_instance_admin, disabled_at IS NOT NULL,
		EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = u.id AND t.confirmed_at IS NOT NULL),
		(SELECT count(*) FROM webauthn_credentials w WHERE w.user_id = u.id),
		(SELECT count(*) FROM identities i WHERE i.user_id = u.id),
		(SELECT count(*) FROM sessions s WHERE s.user_id = u.id AND s.expires_at > now()),
		(SELECT count(*) FROM api_tokens k WHERE k.user_id = u.id AND k.revoked_at IS NULL AND k.expires_at > now()),
		greatest((SELECT max(last_seen_at) FROM sessions s WHERE s.user_id = u.id),
			(SELECT max(last_used_at) FROM api_tokens k WHERE k.user_id = u.id),
			(SELECT max(last_used_at) FROM webauthn_credentials w WHERE w.user_id = u.id),
			-- jig y MCP entran con una aplicación autorizada: sin esto parecerían quietos.
			(SELECT max(last_used_at) FROM oauth_grants g WHERE g.user_id = u.id),
			(SELECT max(last_login_at) FROM identities i WHERE i.user_id = u.id),
			(SELECT max(last_seen_at) FROM known_devices d WHERE d.user_id = u.id))
		FROM users u
		WHERE u.deleted_at IS NULL
			AND (NOT $1 OR u.is_instance_admin)
			-- Segundo paso: una passkey ya lo es; a un agente no se le pide.
			AND (NOT $2 OR (u.kind = 'person' AND NOT EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = u.id AND t.confirmed_at IS NOT NULL)
				AND NOT EXISTS (SELECT 1 FROM webauthn_credentials w WHERE w.user_id = u.id)))
		ORDER BY handle`, f.Administran, f.SinSegundoPaso)
	if err != nil {
		return nil, err
	}
	todas, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Cuenta])
	if err != nil || f.SinActividad <= 0 {
		return todas, err
	}
	limite := ahora.Add(-time.Duration(f.SinActividad) * 24 * time.Hour)
	quietas := todas[:0]
	for _, c := range todas {
		if c.Actividad == nil || !c.Actividad.After(limite) {
			quietas = append(quietas, c)
		}
	}
	return quietas, nil
}

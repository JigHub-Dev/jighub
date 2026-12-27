package cuentas

// La actividad de cada persona: lo último visto de ella o de sus agentes por cualquier puerta (sesión, token, passkey,
// aplicación autorizada como jig o MCP, entrada con un proveedor o dispositivo conocido). La usan el informe de uso de la
// instalación, la revisión de accesos y la desactivación de cuentas inactivas.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/rls"
)

// Persona es la actividad de una cuenta de persona que no se ha borrado.
type Persona struct {
	ID                      uuid.UUID
	Usuario                 string
	Administra, Desactivada bool
	Alta                    time.Time
	Actividad               *time.Time // nil: nunca se vio
	Reactivada              *time.Time // la última vez que se levantó una desactivación
}

// Referencia es desde cuándo lleva quieta: lo más reciente entre su alta, su última actividad y su reactivación.
func (p Persona) Referencia() time.Time {
	out := p.Alta
	for _, t := range []*time.Time{p.Actividad, p.Reactivada} {
		if t != nil && t.After(out) {
			out = *t
		}
	}
	return out
}

// Quieta dice si lleva dias o más sin actividad.
func (p Persona) Quieta(ahora time.Time, dias int) bool {
	return !p.Referencia().After(ahora.Add(-time.Duration(dias) * 24 * time.Hour))
}

// visto es lo último de la cuenta a: greatest ignora los nulos.
const visto = `greatest((SELECT max(last_seen_at) FROM sessions s WHERE s.user_id = a.id),
	(SELECT max(last_used_at) FROM api_tokens k WHERE k.user_id = a.id),
	(SELECT max(last_used_at) FROM webauthn_credentials w WHERE w.user_id = a.id),
	(SELECT max(last_used_at) FROM oauth_grants g WHERE g.user_id = a.id),
	(SELECT max(last_login_at) FROM identities i WHERE i.user_id = a.id),
	(SELECT max(last_seen_at) FROM known_devices d WHERE d.user_id = a.id),
	-- Una máquina de pruebas suya que sigue latiendo: desactivarlo la revocaría.
	(SELECT max(last_seen_at) FROM runners n WHERE n.owner_user_id = a.id AND n.revoked_at IS NULL))`

// actividadDe es lo último visto de la cuenta u, sumando lo de sus agentes. La usan la revisión de accesos y Personas.
const actividadDe = `(SELECT max(` + visto + `) FROM users a WHERE a.id = u.id OR a.responsible_user_id = u.id)`

// Personas devuelve las personas por nombre de usuario, con la actividad de sus agentes sumada a la suya.
func Personas(ctx context.Context, pool *pgxpool.Pool) ([]Persona, error) {
	ctx = rls.Maintenance(ctx, "actividad de las cuentas de la instalación") // idioma: no
	rows, err := pool.Query(ctx, `SELECT u.id, u.handle, u.is_instance_admin, u.disabled_at IS NOT NULL, u.created_at,
		`+actividadDe+`, u.reactivated_at
		FROM users u WHERE u.kind = 'person' AND u.deleted_at IS NULL ORDER BY u.handle`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Persona])
}

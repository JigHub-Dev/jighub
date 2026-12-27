package cuentas

// Qué cuentas se pueden desactivar por inactivas. Nunca se ofrecen solas las de quien administra la instalación (no puede
// quedarse sin administradores) ni las de la única dueña activa de una organización (quedaría sin nadie que la dirija).

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/rls"
)

// Por qué una cuenta inactiva se deja como está.
const (
	SeQuedaPorAdministrar = "admin"
	SeQuedaPorUnicaDuena  = "sole_owner"
)

// Inactiva es una persona que lleva los días pedidos sin actividad. Motivo no vacío: no se desactiva en bloque.
type Inactiva struct {
	Persona
	Motivo string
}

// Inactivas devuelve las personas activas que llevan dias o más sin actividad, por nombre de usuario.
func Inactivas(ctx context.Context, pool *pgxpool.Pool, ahora time.Time, dias int) ([]Inactiva, error) {
	people, err := Personas(ctx, pool)
	if err != nil {
		return nil, err
	}
	owners, err := unicasDuenas(ctx, pool)
	if err != nil {
		return nil, err
	}
	return Clasificar(people, owners, ahora, dias), nil
}

// Clasificar separa las inactivas y dice cuáles se quedan. duenas son las cuentas que dirigen solas alguna organización.
func Clasificar(people []Persona, duenas map[uuid.UUID]bool, ahora time.Time, dias int) []Inactiva {
	out := []Inactiva{}
	for _, p := range people {
		if p.Desactivada || !p.Quieta(ahora, dias) {
			continue
		}
		x := Inactiva{Persona: p}
		switch {
		case p.Administra:
			x.Motivo = SeQuedaPorAdministrar
		case duenas[p.ID]:
			x.Motivo = SeQuedaPorUnicaDuena
		}
		out = append(out, x)
	}
	return out
}

// unicasDuenas son las cuentas que son la única dueña activa de una organización que no es su espacio personal.
func unicasDuenas(ctx context.Context, pool *pgxpool.Pool) (map[uuid.UUID]bool, error) {
	ctx = rls.Maintenance(ctx, "cuentas que dirigen solas una organización") // idioma: no
	rows, err := pool.Query(ctx, `SELECT DISTINCT m.user_id FROM org_members m
		JOIN users u ON u.id = m.user_id AND u.disabled_at IS NULL AND u.kind = 'person'
		WHERE m.role = 'owner'
			AND NOT EXISTS (SELECT 1 FROM org_origins o WHERE o.organization_id = m.org_id AND o.personal)
			AND NOT EXISTS (SELECT 1 FROM org_members n JOIN users w ON w.id = n.user_id AND w.disabled_at IS NULL AND w.kind = 'person'
				WHERE n.org_id = m.org_id AND n.role = 'owner' AND n.user_id <> m.user_id)`)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

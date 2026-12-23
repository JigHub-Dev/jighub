package store

// Cómo se reparte lo que se le pide revisar a un equipo (teams.review_method y review_count), a mano, sin sqlc.

import (
	"context"

	"github.com/google/uuid"
)

const (
	// ReviewByTurn: a quien hace más que no se le pide.
	ReviewByTurn = "turno"
	// ReviewByLoad: a quien menos revisiones tiene pendientes.
	ReviewByLoad = "carga"
	// MaxReviewSplit son las personas a las que puede llegar de una vez una petición repartida.
	MaxReviewSplit = 10
)

// TeamReviewRule es el reparto de un equipo. Method vacío: apagado, la petición llega a todo el equipo o, si se pide, a una.
type TeamReviewRule struct {
	Method string
	Count  int
}

// On dice si el equipo reparte.
func (r TeamReviewRule) On() bool { return r.Method != "" }

// GetTeamReviewRule lee el reparto de un equipo.
func (q *Queries) GetTeamReviewRule(ctx context.Context, team uuid.UUID) (TeamReviewRule, error) {
	var r TeamReviewRule
	err := q.db.QueryRow(ctx, "SELECT review_method, review_count FROM teams WHERE id = $1", team).Scan(&r.Method, &r.Count)
	return r, err
}

// SetTeamReviewRule lo cambia. Quién puede lo decide internal/accounts.
func (q *Queries) SetTeamReviewRule(ctx context.Context, org, team uuid.UUID, r TeamReviewRule) error {
	_, err := q.db.Exec(ctx, "UPDATE teams SET review_method = $1, review_count = $2 WHERE id = $3 AND org_id = $4", r.Method, r.Count, team, org)
	return err
}

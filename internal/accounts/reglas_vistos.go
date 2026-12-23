package accounts

// Vistos buenos que la organización pide en todos sus proyectos (docs/diseno/reglas-de-organizacion.md). Es un suelo: un
// proyecto pide lo mismo o más. Se cambia con las demás reglas, en la web (SetOrgRules).

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/rls"
)

// MaxOrgApprovals es lo más que puede pedir la organización, como un proyecto.
const MaxOrgApprovals = 6

// ReviewFloor es lo mínimo de revisión que la organización pone a sus proyectos.
type ReviewFloor struct {
	// MinApprovals son los vistos buenos para unir; 0, la organización no los pide.
	MinApprovals int
	// DismissOnPush: el visto bueno cae al entrar una versión nueva.
	DismissOnPush bool
	// RequireResolved: no se une con hilos del diff sin resolver.
	RequireResolved bool
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ReviewFloorOf lee el suelo de la organización; sin reglas, ninguno.
func ReviewFloorOf(ctx context.Context, q rowQuerier, org uuid.UUID) (ReviewFloor, error) {
	var f ReviewFloor
	err := q.QueryRow(rls.WithOrg(ctx, org), `SELECT min_approvals, dismiss_on_push, require_resolved FROM org_rules WHERE org_id = $1`, org).
		Scan(&f.MinApprovals, &f.DismissOnPush, &f.RequireResolved)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReviewFloor{}, nil
	}
	return f, err
}

// ReviewFloor es ReviewFloorOf con la base del servicio.
func (s *Service) ReviewFloor(ctx context.Context, org uuid.UUID) (ReviewFloor, error) {
	return ReviewFloorOf(ctx, db.Joined{Pool: s.pool}, org)
}

// saveReviewFloor escribe el suelo en la fila de reglas, que ya tiene que existir; va dentro de la transacción de ctx.
func (s *Service) saveReviewFloor(ctx context.Context, org uuid.UUID, f ReviewFloor) error {
	_, err := db.Joined{Pool: s.pool}.Exec(ctx, `UPDATE org_rules SET min_approvals = $2, dismiss_on_push = $3, require_resolved = $4 WHERE org_id = $1`,
		org, f.MinApprovals, f.DismissOnPush, f.RequireResolved)
	return err
}

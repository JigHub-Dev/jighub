package issues

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Cerrar un hito pasando sus issues abiertas a otro, o dejándolas sin hito (docs/diseno/HITOS.md).

var (
	ErrMilestoneMoveTo  = errors.New("las abiertas pasan a otro hito abierto del proyecto, o se quedan sin hito")
	ErrMilestoneMoveMax = errors.New("este hito tiene demasiadas issues abiertas para pasarlas de una vez (como mucho " + strconv.Itoa(MaxMilestoneOrder) + "): muévelas en tandas desde la lista de issues")
)

// MoveTarget resuelve el destino escrito por una persona o un agente: «none» (sin hito), el id o el título de un hito.
func (s *Service) MoveTarget(ctx context.Context, p conv.Project, ref string) (*uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if ref == "none" {
		return nil, nil
	}
	if id, err := uuid.Parse(ref); err == nil {
		return &id, nil
	}
	m, err := s.MilestoneByTitle(ctx, p, ref)
	if errors.Is(err, ErrMilestone) {
		return nil, ErrMilestoneMoveTo
	} else if err != nil {
		return nil, err
	}
	return &m.ID, nil
}

// CheckMoveTarget dice si las abiertas de from pueden pasar a to, antes de cambiar nada.
func (s *Service) CheckMoveTarget(ctx context.Context, p conv.Project, from uuid.UUID, to *uuid.UUID) error {
	if to == nil {
		return nil
	}
	if *to == from {
		return ErrMilestoneMoveTo
	}
	m, err := s.q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: *to})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && m.State != "open" {
		return ErrMilestoneMoveTo
	}
	return err
}

// CloseMilestone pasa las issues abiertas del hito a to (nil: sin hito), cada una con su evento, y también sus propuestas
// abiertas, y lo cierra. Da cuántas issues pasaron. Si una falla, el hito sigue abierto y repetirlo termina el trabajo. Quien llama ya comprobó project.land.
func (s *Service) CloseMilestone(ctx context.Context, p conv.Project, actor conv.Actor, id uuid.UUID, to *uuid.UUID) (int, error) {
	if _, err := s.q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: id}); errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrMilestone
	} else if err != nil {
		return 0, err
	}
	if err := s.CheckMoveTarget(ctx, p, id, to); err != nil {
		return 0, err
	}
	open, err := s.q.MilestoneIssueNumbers(ctx, store.MilestoneIssueNumbersParams{ProjectID: p.ID, MilestoneID: &id, State: "open",
		MaxRows: MaxMilestoneOrder + 1})
	if err != nil {
		return 0, err
	}
	if len(open) > MaxMilestoneOrder {
		return 0, ErrMilestoneMoveMax
	}
	for i, n := range open { // en su orden, así llegan al final del destino como estaban
		if err := s.SetMilestone(ctx, p, int(n), actor, to); err != nil {
			return i, err
		}
	}
	if err := s.moveOpenProposals(ctx, p, actor, id, to); err != nil {
		return len(open), err
	}
	return len(open), s.SetMilestoneOpen(ctx, p, actor, id, false)
}

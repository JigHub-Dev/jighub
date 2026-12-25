package issues

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// El hito de una propuesta (docs/diseno/HITOS.md). Dice para qué entrega es; el avance y el ritmo del hito siguen saliendo
// solo de sus issues, porque lo que entra en el tronco no siempre pasa por una propuesta.

// MaxMilestoneProposals es cuántas propuestas enseña la página de un hito.
const MaxMilestoneProposals = 50

// MilestoneRef nombra el hito de una propuesta.
type MilestoneRef struct {
	ID    uuid.UUID
	Title string
	State string // open | closed
}

// MilestoneProposal es una propuesta en la página de su hito.
type MilestoneProposal struct {
	Number int
	Title  string
	State  string // open | merged | closed
	Draft  bool
	Author string
}

// MilestoneProposals son las propuestas de un hito: las primeras (abiertas delante) y cuántas hay en cada estado.
type MilestoneProposals struct {
	Items                []MilestoneProposal
	Open, Merged, Closed int
}

// Total es cuántas propuestas tiene el hito.
func (m MilestoneProposals) Total() int { return m.Open + m.Merged + m.Closed }

// ProposalMilestone es el hito de una propuesta; nil si no tiene.
func (s *Service) ProposalMilestone(ctx context.Context, p conv.Project, number int) (*MilestoneRef, error) {
	r, err := s.q.GetProposalMilestone(ctx, store.GetProposalMilestoneParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return &MilestoneRef{ID: r.ID, Title: r.Title, State: r.State}, nil
}

// SetProposalMilestone pone o quita (id == nil) el hito de una propuesta. Quien llama leyó la propuesta y comprobó
// project.land, como en un issue.
func (s *Service) SetProposalMilestone(ctx context.Context, p conv.Project, number int, actor conv.Actor, id *uuid.UUID) error {
	var title string
	if id != nil {
		m, err := s.q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: *id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMilestone
		} else if err != nil {
			return err
		}
		title = m.Title
	}
	before, err := s.ProposalMilestone(ctx, p, number)
	if err != nil {
		return err
	}
	n, err := s.q.SetProposalMilestone(ctx, store.SetProposalMilestoneParams{ProjectID: p.ID, Number: int32(number), MilestoneID: id})
	if err != nil || n == 0 {
		return err
	}
	sub := proposalSubject(p, number)
	switch {
	case id != nil:
		return s.conv.RecordEvent(ctx, sub, actor, "milestoned", map[string]any{"title": title})
	case before != nil:
		return s.conv.RecordEvent(ctx, sub, actor, "demilestoned", map[string]any{"title": before.Title})
	}
	return nil
}

// MilestoneProposals lee las propuestas de un hito. Quien llama ya comprobó que se puede leer el proyecto.
func (s *Service) MilestoneProposals(ctx context.Context, p conv.Project, id uuid.UUID) (MilestoneProposals, error) {
	var out MilestoneProposals
	counts, err := s.q.CountMilestoneProposals(ctx, store.CountMilestoneProposalsParams{ProjectID: p.ID, MilestoneID: id})
	if err != nil {
		return out, err
	}
	for _, c := range counts {
		switch c.State {
		case "open":
			out.Open = int(c.N)
		case "merged":
			out.Merged = int(c.N)
		case "closed":
			out.Closed = int(c.N)
		}
	}
	rows, err := s.q.ListMilestoneProposals(ctx, store.ListMilestoneProposalsParams{ProjectID: p.ID, MilestoneID: id, MaxRows: MaxMilestoneProposals})
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.Items = append(out.Items, MilestoneProposal{Number: int(r.Number), Title: r.Title, State: r.State, Draft: r.Draft, Author: r.AuthorName})
	}
	return out, nil
}

// moveOpenProposals pasa las propuestas abiertas de un hito que se cierra al mismo destino que sus issues.
func (s *Service) moveOpenProposals(ctx context.Context, p conv.Project, actor conv.Actor, from uuid.UUID, to *uuid.UUID) error {
	// De a tandas hasta vaciarlo: cada una que pasa deja de salir en la siguiente (to nunca es from).
	for {
		open, err := s.q.OpenMilestoneProposals(ctx, store.OpenMilestoneProposalsParams{ProjectID: p.ID, MilestoneID: from, MaxRows: MaxMilestoneOrder})
		if err != nil {
			return err
		}
		for _, n := range open {
			if err := s.SetProposalMilestone(ctx, p, int(n), actor, to); err != nil {
				return err
			}
		}
		if len(open) < MaxMilestoneOrder {
			return nil
		}
	}
}

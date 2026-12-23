package roadmap

// Simulacro de ApplyMilestone (`dry_run`): un MilestoneEditor que lee como el de verdad, comprueba lo que se comprueba antes
// de escribir y no escribe nada. Solo lleva dentro el lector: no tiene con qué escribir. No mira los topes de escritura.

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Rehearsal es ese editor.
type Rehearsal struct{ MilestoneLister }

// taken dice si en p ya hay otro hito (distinto de but) con ese título.
func (r Rehearsal) taken(ctx context.Context, p conv.Project, title string, but uuid.UUID) error {
	ms, err := r.Milestones(ctx, p)
	if err != nil {
		return err
	}
	for _, m := range ms {
		if m.ID != but && strings.EqualFold(m.Title, strings.TrimSpace(title)) {
			return issues.ErrMilestoneDup
		}
	}
	return nil
}

// CreateMilestone no crea: el hito que devuelve no tiene ID.
func (r Rehearsal) CreateMilestone(ctx context.Context, p conv.Project, _ conv.Actor, in issues.MilestoneInput) (issues.Milestone, error) {
	if err := in.Validate(); err != nil {
		return issues.Milestone{}, err
	}
	return issues.Milestone{}, r.taken(ctx, p, in.Title, uuid.Nil)
}

// UpdateMilestone no cambia nada.
func (r Rehearsal) UpdateMilestone(ctx context.Context, p conv.Project, _ conv.Actor, id uuid.UUID, in issues.MilestoneInput) error {
	if err := in.Validate(); err != nil {
		return err
	}
	return r.taken(ctx, p, in.Title, id)
}

// SetMilestoneOpen no cambia nada: que el hito existe ya se leyó.
func (Rehearsal) SetMilestoneOpen(context.Context, conv.Project, conv.Actor, uuid.UUID, bool) error {
	return nil
}

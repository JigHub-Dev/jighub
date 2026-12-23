package issues

// Los issues de la cola de primera contribución (conv/retencion.go).

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"jighub/internal/conv"
)

// holdIssue deja en la cola el issue que abre quien nunca ha participado. Uno que sale de otra cosa (una discusión, un borrador
// de tablero) no se puede dejar esperando: al aprobarlo ya no sabría de dónde venía.
func (s *Service) holdIssue(ctx context.Context, p conv.Project, actor conv.Actor, title, body string, in CreateInput) error {
	if in.Lock != nil || in.InTx != nil {
		return conv.ErrHeldConversion
	}
	return s.conv.Hold(ctx, p, actor, conv.Held{Kind: conv.HeldKindIssue, Title: title, Body: body, Extra: conv.HeldExtra{Issue: &conv.HeldIssue{
		Kind: in.Kind, Labels: in.LabelIDs, Assignees: in.Assignees, Milestone: in.MilestoneID, Type: in.TypeID, Estimate: in.Estimate, Due: in.Due,
	}}})
}

// ApproveHeld abre el issue que esperaba en la cola, firmado por su autor: ahora toma número, avisa y dispara lo que dispare.
// by ya se comprobó que es una persona que mantiene el proyecto.
func (s *Service) ApproveHeld(ctx context.Context, p conv.Project, h conv.Held, by uuid.UUID) (Issue, error) {
	if h.Kind != conv.HeldKindIssue || h.ProjectID != p.ID || h.State == conv.HeldApproved {
		return Issue{}, conv.ErrHeldDecided
	}
	x := conv.HeldIssue{}
	if h.Extra.Issue != nil {
		x = *h.Extra.Issue
	}
	in := CreateInput{Title: h.Title, Body: h.Body, Kind: x.Kind, LabelIDs: x.Labels, Assignees: x.Assignees, MilestoneID: x.Milestone,
		TypeID: x.Type, Estimate: x.Estimate, Due: x.Due}
	out, err := s.Create(conv.Releasing(ctx, p.ID, h.ID, by), p, h.Actor(), in)
	// Mientras esperaba pudieron borrar el hito o el tipo, o cambiar la escala: el issue entra sin ellos.
	if errors.Is(err, ErrMilestone) || errors.Is(err, ErrType) || errors.Is(err, ErrEstimate) || errors.Is(err, ErrEstimatesOff) {
		in.MilestoneID, in.TypeID, in.Estimate = nil, nil, ""
		out, err = s.Create(conv.Releasing(ctx, p.ID, h.ID, by), p, h.Actor(), in)
	}
	return out, err
}

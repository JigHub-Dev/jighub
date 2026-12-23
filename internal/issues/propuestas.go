package issues

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Responsables de una propuesta: se asignan como los de un issue (a quién se puede, a quién se avisa y qué queda en la
// conversación). Viven aquí para usar las mismas reglas; quién puede asignar lo decide quien llama.

func proposalSubject(p conv.Project, number int) conv.Subject {
	return conv.Subject{Project: p, Kind: "proposal", Key: strconv.Itoa(number)}
}

// ProposalAssignees son los responsables de una propuesta, los más viejos primero.
func (s *Service) ProposalAssignees(ctx context.Context, p conv.Project, number int) ([]Assignee, error) {
	rows, err := s.q.ListProposalAssignees(ctx, store.ListProposalAssigneesParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil {
		return nil, err
	}
	out := make([]Assignee, 0, len(rows))
	for _, a := range rows {
		out = append(out, Assignee{Name: a.Name, Kind: a.Kind, UserID: a.UserID})
	}
	return out, nil
}

// AssignProposal asigna la propuesta. Con newAgent, name puede ser un agente que todavía no tiene cuenta ni entró nada
// (como AssignAgent). La propuesta tiene que existir: quien llama la leyó y pasa su título.
func (s *Service) AssignProposal(ctx context.Context, p conv.Project, number int, title string, actor conv.Actor, name string, newAgent bool) error {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	a, err := s.resolveAssignee(ctx, p, name)
	if newAgent && errors.Is(err, ErrAssignee) && !errors.Is(err, errOutsider) {
		if !agentName.MatchString(name) {
			return ErrAgentName
		}
		a, err = Assignee{Name: name, Kind: "agent"}, nil
	}
	if err != nil {
		return err
	}
	n, err := s.q.AssignProposal(ctx, store.AssignProposalParams{ProjectID: p.ID, Number: int32(number), Name: a.Name, Kind: a.Kind, UserID: a.UserID, AssignedBy: actor.Name})
	if err != nil || n == 0 {
		return err
	}
	sub := proposalSubject(p, number)
	if err := s.conv.RecordEvent(ctx, sub, actor, "assigned", map[string]any{"who": a.Name, "kind": a.Kind}); err != nil {
		return err
	}
	if a.UserID != nil {
		if err := s.conv.AutoSubscribe(ctx, sub, *a.UserID, conv.ReasonAssigned); err != nil {
			return err
		}
	}
	switch {
	case a.Kind == "person" && a.UserID != nil && !(actor.UserID != nil && *actor.UserID == *a.UserID):
		return s.conv.Notify(ctx, sub, a.UserID, "", "assigned", actor, title)
	case a.Kind == "agent":
		return s.conv.Notify(ctx, sub, nil, a.Name, "assigned", actor, title)
	}
	return nil
}

// UnassignProposal quita a un responsable.
func (s *Service) UnassignProposal(ctx context.Context, p conv.Project, number int, actor conv.Actor, name string) error {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	n, err := s.q.UnassignProposal(ctx, store.UnassignProposalParams{ProjectID: p.ID, Number: int32(number), Name: name})
	if err != nil || n == 0 {
		return err
	}
	return s.conv.RecordEvent(ctx, proposalSubject(p, number), actor, "unassigned", map[string]any{"who": name})
}

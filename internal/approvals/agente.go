package approvals

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Own dice si lo retenido lo dejó esa cuenta de agente: la misma regla con que puede retirarlo.
func (s *Service) Own(ctx context.Context, p store.Project, agent uuid.UUID, a jigd.Approval) (bool, error) {
	return s.ownHeld(ctx, p, agent, a)
}

// ownHeld dice si lo retenido lo dejó el propio agente, que es lo único que un agente puede retirar: ni lo de su responsable ni lo de
// otro agente. Vale si la propuesta que espera por ello es suya; si no espera ninguna, si lo entró su carril, sin declarar otro autor y
// con ese nombre probado como suyo (provenAccounts). Una propuesta ajena en el motivo, o un responsable que no es el suyo, lo niegan.
func (s *Service) ownHeld(ctx context.Context, p store.Project, agent uuid.UUID, a jigd.Approval) (bool, error) {
	if jigd.TrunkOf(ctx) == "" { // las aprobaciones de una propuesta son las de principal
		rows, err := s.Q.ListPendingProposals(ctx, p.ID)
		if err != nil {
			return false, err
		}
		proposed := false
		for _, pr := range rows {
			if pr.PendingApproval == nil || *pr.PendingApproval != a.ID {
				continue
			}
			if pr.AuthorID == nil || *pr.AuthorID != agent {
				return false, nil
			}
			proposed = true
		}
		if proposed {
			return true, nil
		}
	}
	for _, n := range proposalNumbers(a.Motive) {
		pr, err := s.Q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: n})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		if pr.AuthorID == nil || *pr.AuthorID != agent {
			return false, nil
		}
	}
	u, err := s.Q.GetUser(ctx, agent)
	if err != nil {
		return false, err
	}
	if a.Agent == "" || a.Responsible != nil && otherResponsible(u, a.Responsible.ID) {
		return false, nil
	}
	for _, name := range []string{a.Agent, a.Author} {
		if name == "" {
			continue
		}
		accounts, err := provenAccounts(ctx, s.Q, p, name, proof{at: a.CreatedMs})
		if err != nil {
			return false, err
		}
		if !slices.ContainsFunc(accounts, func(x store.User) bool { return x.ID == agent }) {
			return false, nil
		}
	}
	return true, nil
}

// otherResponsible dice si jig anotó como responsable a una cuenta u organización de jighub que no es la del agente u.
func otherResponsible(u store.User, responsible string) bool {
	kind, raw, _ := strings.Cut(responsible, ":")
	id, err := uuid.Parse(raw)
	if err != nil {
		return false // no lo asignó jighub
	}
	switch kind {
	case "user":
		return u.ResponsibleUserID == nil || *u.ResponsibleUserID != id
	case "org":
		return u.ResponsibleOrgID == nil || *u.ResponsibleOrgID != id
	}
	return false
}

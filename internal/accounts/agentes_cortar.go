package accounts

// Cortar de una vez todas las credenciales de un agente sin desactivarlo ni pausarlo: tokens, sesiones, autorizaciones de
// jig y de la terminal, runners y políticas de CI que usan su cuenta. Lo pide quien puede frenarlo (MayStopAgent) o el
// propio agente: solo quita. No se deshace; las credenciales nuevas se crean por los caminos de siempre.

import (
	"context"

	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const agentCutReason = "credenciales del agente cortadas" // idioma: no, motivo que se guarda

// CutAgentCredentials revoca todo lo que el agente tiene para actuar y dice cuánto fue.
func (s *Service) CutAgentCredentials(ctx context.Context, c Caller, agent store.User) (CutDone, error) {
	var cut CutDone
	if agent.Kind != "agent" || agent.DeletedAt.Valid {
		return cut, errFijo(KindNotFound, textos.OrgAErrNoAgent)
	}
	if c.Actor.ID != agent.ID {
		may, err := s.MayStopAgent(ctx, c, agent)
		if err != nil {
			return cut, err
		}
		if !may {
			return cut, errFijo(KindNotFound, textos.OrgAErrNoAgent)
		}
	}
	ctx = cutEverywhere(ctx)
	err := s.tx(ctx, nil, func(q *store.Queries) error {
		if err := lockOut(ctx, q, agent.ID); err != nil {
			return err
		}
		by := c.Actor.ID
		var err error
		if cut, err = RevokeAccess(ctx, q, Cut{User: agent.ID, By: &by, Reason: agentCutReason}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: agent.ResponsibleOrgID, Action: audit.AgentCredentialsCut, ResourceKind: "agent",
			ResourceID: agent.Handle, IP: c.IP, Detail: cut.detail(map[string]any{})}.By(c.Actor))
	})
	if err != nil {
		return CutDone{}, err
	}
	s.NotifyRevokedRunners(ctx, cut.Runners, agentCutReason)
	return cut, nil
}

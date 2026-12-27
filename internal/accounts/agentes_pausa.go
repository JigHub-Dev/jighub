package accounts

// La pausa de un agente corta al instante todo lo que pueda hacer sin tocar sus credenciales: siguen guardadas y vuelven a
// valer al quitarla. No es desactivar (SetAgentDisabled), que las revoca. La niega authz en cada decisión (authz/agentes.go).

import (
	"context"
	"strings"
	"unicode/utf8"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxPauseReason es lo más largo que puede ser el motivo de una pausa.
const MaxPauseReason = 300

// NoSuchAgent es la respuesta única para un agente que no existe y para uno ajeno.
var NoSuchAgent = textos.OrgAErrNoAgent.En(idioma.ES)

// MayStopAgent dice si quien llama puede frenar a ese agente: quien lo gestiona con su sesión, o la persona cuyo token lleva
// account.sessions y responde HOY por él. Un agente no frena a otro. Frenar no da poder; quitar el freno va aparte.
func (s *Service) MayStopAgent(ctx context.Context, c Caller, agent store.User) (bool, error) {
	if agent.Kind != "agent" || agent.DeletedAt.Valid || !c.Actor.IsHuman() {
		return false, nil
	}
	t := c.Actor.Token
	if t == nil {
		return s.az.Can(ctx, c.Actor, authz.AgentManage, authz.AgentRes(agent)), nil
	}
	if !s.az.Can(ctx, c.Actor, authz.AccountSessions, authz.UserRes(c.Actor.ID)) {
		return false, nil
	}
	if org := agent.ResponsibleOrgID; org != nil {
		if t.DenyOrgs[*org] {
			return false, nil
		}
		shut, err := s.az.SSOShutsToken(ctx, c.Actor, *org)
		if err != nil || shut {
			return false, err
		}
	}
	return s.az.RespondsFor(ctx, c.Actor.ID, agent)
}

// PauseAgent pone en pausa a un agente. El propio agente puede pedirlo para sí.
func (s *Service) PauseAgent(ctx context.Context, c Caller, agent store.User, reason string) error {
	if agent.Kind != "agent" || agent.DeletedAt.Valid {
		return errFijo(KindNotFound, textos.OrgAErrNoAgent)
	}
	if c.Actor.ID != agent.ID {
		may, err := s.MayStopAgent(ctx, c, agent)
		if err != nil {
			return err
		}
		if !may {
			return errFijo(KindNotFound, textos.OrgAErrNoAgent)
		}
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > MaxPauseReason {
		return errCon1(KindInvalid, textos.OrgAErrPauseReason, MaxPauseReason)
	}
	reason = redactReason(reason)
	if agent.DisabledAt.Valid {
		return errCon1(KindConflict, textos.OrgAErrAgentOff, agent.Handle)
	}
	ctx = cutEverywhere(ctx)
	err := s.tx(ctx, nil, func(q *store.Queries) error {
		n, err := q.SetAgentPause(ctx, store.SetAgentPauseParams{ID: agent.ID, At: ts(s.now()), ByUser: c.Actor.ID, Reason: reason})
		if err != nil {
			return err
		}
		if n == 0 {
			return errCon1(KindConflict, textos.OrgAErrAlreadyPaused, agent.Handle)
		}
		return audit.Write(ctx, q, audit.Event{OrgID: agent.ResponsibleOrgID, Action: audit.AgentPaused, ResourceKind: "agent",
			ResourceID: agent.Handle, IP: c.IP, Detail: map[string]any{"motivo": reason}}.By(c.Actor))
	})
	if err == nil {
		s.agentState(ctx, AgentStateNotice{By: c.Actor, Agents: []store.User{agent}, Paused: true})
	}
	return err
}

// UnpauseAgent quita la pausa. Devuelve poder: solo lo hace una persona que gestiona al agente, con su sesión.
func (s *Service) UnpauseAgent(ctx context.Context, c Caller, agent store.User) error {
	if agent.Kind != "agent" || agent.DeletedAt.Valid {
		return errFijo(KindNotFound, textos.OrgAErrNoAgent)
	}
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return errFijo(KindForbidden, textos.OrgAErrUnpauseWho)
	}
	if err := s.must(ctx, c, authz.AgentManage, authz.AgentRes(agent), agent.ResponsibleOrgID, "agent", agent.Handle); err != nil {
		return err
	}
	ctx = cutEverywhere(ctx)
	err := s.tx(ctx, nil, func(q *store.Queries) error {
		n, err := q.ClearAgentPause(ctx, agent.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return errCon1(KindConflict, textos.OrgAErrNotPaused, agent.Handle)
		}
		return audit.Write(ctx, q, audit.Event{OrgID: agent.ResponsibleOrgID, Action: audit.AgentUnpaused, ResourceKind: "agent",
			ResourceID: agent.Handle, IP: c.IP}.By(c.Actor))
	})
	if err == nil {
		s.agentState(ctx, AgentStateNotice{By: c.Actor, Agents: []store.User{agent}, Paused: true, Resumed: true})
	}
	return err
}

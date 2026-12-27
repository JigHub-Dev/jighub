package accounts

// Parar el enjambre (docs/diseno/PARAR-EL-ENJAMBRE.md): un proyecto, o todos los agentes por los que responde una persona,
// dejan de actuar pero siguen leyendo y preguntando. La pausa (agentes_pausa.go) es otra cosa: no deja ni leer. Parar quita
// poder y lo puede pedir un token; reanudar solo una persona en la web. El freno se aplica en internal/parada.

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// HaltNotice es lo que se acaba de parar, para avisar. Con Project es un proyecto; si no, Agents.
type HaltNotice struct {
	By      authz.Actor
	Project *store.Project
	Name    string // «organización/proyecto»
	Agents  []store.User
	Reason  string
}

// AgentStateNotice es un agente, o el enjambre de un proyecto, que se paró o vuelve. Sin el motivo.
type AgentStateNotice struct {
	By      authz.Actor
	Project *store.Project // el enjambre entero; si no, Agents
	Agents  []store.User
	Resumed bool
	Paused  bool // pausa (agentes_pausa.go); si no, parada
}

func (s *Service) agentState(ctx context.Context, n AgentStateNotice) {
	if s.OnAgentState != nil {
		s.OnAgentState(ctx, n)
	}
}

func haltReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > MaxPauseReason {
		return "", errCon1(KindInvalid, textos.OrgEMotivoHasta, MaxPauseReason)
	}
	return redactReason(reason), nil
}

// webOnly es la regla de reanudar: una persona con su sesión en la web.
func webOnly(c Caller) error {
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return errFijo(KindForbidden, textos.OrgEReanudaPersona)
	}
	return nil
}

// HaltProject para el enjambre de un proyecto. Lo pide una persona con los ajustes del proyecto, también con un token que
// lleve ese permiso. name es «organización/proyecto».
func (s *Service) HaltProject(ctx context.Context, c Caller, p store.Project, name, reason string) error {
	if !c.Actor.IsHuman() {
		return errFijo(KindForbidden, textos.OrgEParaPersona)
	}
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.ID.String()); err != nil {
		return err
	}
	reason, err := haltReason(reason)
	if err != nil {
		return err
	}
	err = s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		n, err := q.InsertProjectHalt(ctx, store.InsertProjectHaltParams{ProjectID: p.ID, ByUser: c.Actor.ID, Reason: reason, At: ts(s.now())})
		if err != nil {
			return err
		}
		if n == 0 {
			return errFijo(KindConflict, textos.OrgEYaParado)
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.SwarmHalted, ResourceKind: "project", ResourceID: p.ID.String(),
			IP: c.IP, Detail: map[string]any{"project_id": p.ID.String(), "motivo": reason}}.By(c.Actor))
	})
	if err == nil {
		s.agentState(ctx, AgentStateNotice{By: c.Actor, Project: &p})
		if s.OnHalt != nil {
			s.OnHalt(ctx, HaltNotice{By: c.Actor, Project: &p, Name: name, Reason: reason})
		}
	}
	return err
}

// ResumeProject reanuda el enjambre del proyecto.
func (s *Service) ResumeProject(ctx context.Context, c Caller, p store.Project) error {
	if err := webOnly(c); err != nil {
		return err
	}
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.ID.String()); err != nil {
		return err
	}
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		n, err := q.DeleteProjectHalt(ctx, p.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return errFijo(KindConflict, textos.OrgENoParado)
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.SwarmResumed, ResourceKind: "project", ResourceID: p.ID.String(),
			IP: c.IP, Detail: map[string]any{"project_id": p.ID.String()}}.By(c.Actor))
	})
	if err == nil {
		s.agentState(ctx, AgentStateNotice{By: c.Actor, Project: &p, Resumed: true})
	}
	return err
}

// HaltAgent para a un solo agente. Lo pide quien puede frenarlo (MayStopAgent). already dice que ya estaba parado.
func (s *Service) HaltAgent(ctx context.Context, c Caller, agent store.User, reason string) (already bool, err error) {
	may, err := s.MayStopAgent(ctx, c, agent)
	if err != nil {
		return false, err
	}
	if !may {
		return false, errFijo(KindNotFound, textos.OrgAErrNoAgent)
	}
	if reason, err = haltReason(reason); err != nil {
		return false, err
	}
	ctx = cutEverywhere(ctx)
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		n, err := q.SetAgentHalt(ctx, store.SetAgentHaltParams{ID: agent.ID, At: ts(s.now()), ByUser: c.Actor.ID, Reason: reason})
		if err != nil {
			return err
		}
		if n == 0 {
			already = true
			return nil
		}
		return audit.Write(ctx, q, audit.Event{OrgID: agent.ResponsibleOrgID, Action: audit.AgentHalted, ResourceKind: "agent", ResourceID: agent.Handle,
			IP: c.IP, Detail: map[string]any{"motivo": reason}}.By(c.Actor))
	})
	if err == nil && !already {
		s.agentState(ctx, AgentStateNotice{By: c.Actor, Agents: []store.User{agent}})
		if s.OnHalt != nil {
			s.OnHalt(ctx, HaltNotice{By: c.Actor, Agents: []store.User{agent}, Reason: reason})
		}
	}
	return already, err
}

// HaltAgents para todos los agentes por los que responde c (ListAgentsOfUser) y devuelve los que paró ahora. Lo pide una
// persona, también con un token que lleve account.sessions.
func (s *Service) HaltAgents(ctx context.Context, c Caller, reason string) ([]string, error) {
	if !c.Actor.IsHuman() {
		return nil, errFijo(KindForbidden, textos.OrgEAgentesParaPersona)
	}
	if c.Actor.Token != nil {
		if err := s.must(ctx, c, authz.AccountSessions, authz.UserRes(c.Actor.ID), nil, "user", c.Actor.Handle); err != nil {
			return nil, err
		}
	}
	reason, err := haltReason(reason)
	if err != nil {
		return nil, err
	}
	agents, err := s.q.ListAgentsOfUser(ctx, &c.Actor.ID)
	if err != nil {
		return nil, err
	}
	halted, done := []string{}, []store.User{}
	ctx = cutEverywhere(ctx)
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		for _, a := range agents {
			if a.DeletedAt.Valid || a.DisabledAt.Valid || a.HaltedAt.Valid {
				continue
			}
			n, err := q.SetAgentHalt(ctx, store.SetAgentHaltParams{ID: a.ID, At: ts(s.now()), ByUser: c.Actor.ID, Reason: reason})
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			if err := audit.Write(ctx, q, audit.Event{Action: audit.AgentHalted, ResourceKind: "agent", ResourceID: a.Handle, IP: c.IP,
				Detail: map[string]any{"motivo": reason}}.By(c.Actor)); err != nil {
				return err
			}
			halted, done = append(halted, a.Handle), append(done, a)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(done) > 0 {
		s.agentState(ctx, AgentStateNotice{By: c.Actor, Agents: done})
		if s.OnHalt != nil {
			s.OnHalt(ctx, HaltNotice{By: c.Actor, Agents: done, Reason: reason})
		}
	}
	return halted, nil
}

// ResumeAgent reanuda un agente parado. Solo quien lo gestiona, con su sesión.
func (s *Service) ResumeAgent(ctx context.Context, c Caller, agent store.User) error {
	if agent.Kind != "agent" || agent.DeletedAt.Valid {
		return errFijo(KindNotFound, textos.OrgAErrNoAgent)
	}
	if err := webOnly(c); err != nil {
		return err
	}
	if err := s.must(ctx, c, authz.AgentManage, authz.AgentRes(agent), agent.ResponsibleOrgID, "agent", agent.Handle); err != nil {
		return err
	}
	ctx = cutEverywhere(ctx)
	err := s.tx(ctx, nil, func(q *store.Queries) error {
		n, err := q.ClearAgentHalt(ctx, agent.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return errCon1(KindConflict, textos.OrgEAgenteNoParado, agent.Handle)
		}
		return audit.Write(ctx, q, audit.Event{OrgID: agent.ResponsibleOrgID, Action: audit.AgentUnhalted, ResourceKind: "agent",
			ResourceID: agent.Handle, IP: c.IP}.By(c.Actor))
	})
	if err == nil {
		s.agentState(ctx, AgentStateNotice{By: c.Actor, Agents: []store.User{agent}, Resumed: true})
	}
	return err
}

// ResumeAgents reanuda todos los agentes parados por los que responde c y devuelve cuáles.
func (s *Service) ResumeAgents(ctx context.Context, c Caller) ([]string, error) {
	if err := webOnly(c); err != nil {
		return nil, err
	}
	agents, err := s.q.ListAgentsOfUser(ctx, &c.Actor.ID)
	if err != nil {
		return nil, err
	}
	resumed := []string{}
	for _, a := range agents {
		if a.DeletedAt.Valid || !a.HaltedAt.Valid {
			continue
		}
		if err := s.ResumeAgent(ctx, c, a); err != nil {
			var e *Error
			if errors.As(err, &e) && e.Kind == KindConflict { // lo reanudaron mientras tanto
				continue
			}
			return resumed, err
		}
		resumed = append(resumed, a.Handle)
	}
	return resumed, nil
}

// redactReason tapa las claves del motivo de una parada o una pausa sin pasarse del tope de la columna.
func redactReason(reason string) string {
	out := claves.Redact(reason)
	if r := []rune(out); len(r) > MaxPauseReason {
		return string(r[:MaxPauseReason])
	}
	return out
}

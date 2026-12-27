package webhooks

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// Parar, reanudar y contener (docs/diseno/PARAR-EL-ENJAMBRE.md): como el resto de lo de los agentes, solo para quien lo marca y
// para los miembros al recoger eventos. Nunca el motivo que escribió quien lo hizo.

// Más motivos de `reason` en agent.stopped y agent.resumed (los de los topes están en cola.go).
const (
	StopHalted  = "halted" // lo paró una persona (un agente, o el enjambre entero del proyecto)
	StopPaused  = "paused" // en pausa: no puede ni leer
	ResumeLimit = "limit"  // agent.resumed: una persona le quitó el freno de un tope
)

// agentActiveFor es cuánto hace que un agente pidió tarea para contar que trabaja en un proyecto.
const agentActiveFor = 24 * time.Hour

// AgentState es que un agente, o el enjambre de un proyecto, quedó parado o vuelve.
type AgentState struct {
	// Project: solo en ese proyecto. nil: en los que el agente está trabajando (pidió tarea hace poco o tiene una tomada).
	Project *uuid.UUID
	Agent   *uuid.UUID // nil: todos los del proyecto
	Resumed bool
	Reason  string    // StopHalted, StopPaused, ResumeLimit, StopBudget…
	By      uuid.UUID // quien lo hizo
}

// AgentStateChanged manda agent.stopped o agent.resumed.
func (b Bridge) AgentStateChanged(ctx context.Context, x AgentState) {
	typ := AgentStopped
	if x.Resumed {
		typ = AgentResumed
	}
	var only []uuid.UUID
	if x.Project != nil {
		only = []uuid.UUID{*x.Project}
	}
	b.agentEmit(ctx, typ, x.Agent, x.By, only, map[string]any{"reason": x.Reason})
}

// AgentContained manda agent.contained en los proyectos donde se hizo algo y en los que el agente está trabajando.
func (b Bridge) AgentContained(ctx context.Context, agent, by uuid.UUID, projects []uuid.UUID) {
	ctx, cancel := detached(ctx)
	defer cancel()
	u, err := b.S.q.GetUser(ctx, agent)
	if err != nil {
		slog.Warn("webhooks: no se pudo avisar de un agente contenido", "cuenta", agent, "error", err)
		return
	}
	all := slices.Clone(projects)
	for _, id := range b.agentProjects(ctx, u) {
		if !slices.Contains(all, id) {
			all = append(all, id)
		}
	}
	if len(all) > 0 {
		b.agentEmit(ctx, AgentContained, &agent, by, all, map[string]any{})
	}
}

// agentProjects son los proyectos donde el agente está trabajando.
func (b Bridge) agentProjects(ctx context.Context, agent store.User) []uuid.UUID {
	ids, err := b.S.q.AgentActiveProjects(rls.Maintenance(ctx, "webhooks: un agente parado se cuenta donde trabaja, en cualquier organización"), // idioma: no (va al registro)
		store.AgentActiveProjectsParams{AgentID: agent.ID, Handle: agent.Handle, Owner: agent.ResponsibleUserID,
			Since: pgtype.Timestamptz{Time: time.Now().Add(-agentActiveFor), Valid: true}})
	if err != nil {
		slog.Warn("webhooks: no se supo dónde trabaja el agente", "agente", agent.Handle, "error", err)
	}
	return ids
}

// agentEmit manda un evento sobre un agente a cada proyecto; con projects nil, a los que el agente está trabajando.
func (b Bridge) agentEmit(ctx context.Context, typ string, agent *uuid.UUID, by uuid.UUID, projects []uuid.UUID, data map[string]any) {
	ctx, cancel := detached(ctx)
	defer cancel()
	// Quien para a su agente no tiene por qué ver los proyectos de otra organización donde trabaja: allí también se cuenta.
	ctx = rls.Maintenance(ctx, "webhooks: parar o reanudar a un agente se anota en cada proyecto donde trabaja") // idioma: no (va al registro)
	handle := ""
	if agent != nil {
		u, err := b.S.q.GetUser(ctx, *agent)
		if err != nil {
			slog.Warn("webhooks: no se pudo avisar sobre un agente", "tipo", typ, "cuenta", *agent, "error", err)
			return
		}
		handle = u.Handle
		if projects == nil {
			projects = b.agentProjects(ctx, u)
		}
	}
	var actor string
	var account *uuid.UUID
	if by != uuid.Nil {
		if u, err := b.S.q.GetUser(ctx, by); err == nil {
			actor, account = u.Handle, &by
		}
	}
	for _, id := range projects {
		org, p, ok := b.project(ctx, id)
		if !ok {
			continue
		}
		d := maps.Clone(data)
		d["url"] = b.S.ProjectURL(org, p, "/enjambre")
		if handle != "" {
			d["agent"] = handle
		}
		ev := Event{Org: org, Project: p, Type: typ, Actor: actor, Data: d}
		b.record(ctx, ev, account, 0)
		b.S.Emit(ctx, ev)
	}
}

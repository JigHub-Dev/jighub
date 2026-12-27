package webhooks

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Lo de la cola de agentes es de los miembros: se anota en `events` solo para ellos (swarmFeed), el comodín no lo incluye
// (Explicit) y no viaja nada de lo escrito en el issue ni en sus intentos, así una entrega o un chat con gente de fuera no lo enseñan.

// QueuedWork avisa de un issue que queda para repartir (issues.Service.OnQueued).
func (b Bridge) QueuedWork(ctx context.Context, p conv.Project, w issues.QueuedWork) {
	needs := w.Needs
	if needs == nil {
		needs = []string{}
	}
	b.queueEmit(ctx, p, QueueAdded, w.By, w.Number, map[string]any{"priority": issues.PriorityLabel(w.Priority), "needs": needs})
}

// queueEmit manda un evento de la cola sobre un issue; by es la cuenta que lo causó (cero: nadie).
func (b Bridge) queueEmit(ctx context.Context, p conv.Project, typ string, by uuid.UUID, number int, data map[string]any) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, p.ID)
	if !ok {
		return
	}
	var actor string
	var account *uuid.UUID
	if by != uuid.Nil {
		if u, err := b.S.q.GetUser(ctx, by); err == nil {
			actor, account = u.Handle, &by
		}
	}
	data["number"] = number
	data["url"] = b.S.ProjectURL(org, full, "/issues/"+strconv.Itoa(number)+"#cola")
	ev := Event{Org: org, Project: full, Type: typ, Actor: actor, Data: data}
	b.record(ctx, ev, account, txOf(data["tx"]))
	b.S.Emit(ctx, ev)
}

// Cómo se soltó o falló una tarea (`outcome`).
const (
	OutcomeReleased  = "released"   // queue.released: la soltó quien la tenía
	OutcomeTakenBack = "taken_back" // queue.released: se la quitó una persona
	OutcomeExpired   = "expired"    // queue.failed: se le acabó el plazo
	OutcomeReverted  = "reverted"   // queue.failed: su cambio se revirtió
)

// QueueMoved avisa de lo que le pasó a una tarea de la cola (issues.Service.OnQueueMove).
func (b Bridge) QueueMoved(ctx context.Context, p conv.Project, m issues.QueueMove) {
	data := map[string]any{}
	if m.Agent != "" {
		data["agent"] = m.Agent
	}
	if m.MaxTries > 0 {
		data["tries"], data["max_tries"] = m.Tries, m.MaxTries
	}
	typ := ""
	switch m.Kind {
	case issues.MoveTaken:
		typ, data["until"] = QueueTaken, m.Until.UTC().Format(time.RFC3339)
	case issues.MoveReleased:
		typ, data["outcome"] = QueueReleased, OutcomeReleased
	case issues.MoveTakenBack:
		typ, data["outcome"] = QueueReleased, OutcomeTakenBack
	case issues.MoveRelayed:
		typ = QueueRelayed
	case issues.MoveExpired:
		typ, data["outcome"] = QueueFailed, OutcomeExpired
	case issues.MoveReverted:
		typ, data["outcome"] = QueueFailed, OutcomeReverted
		if m.Tx > 0 { // el cambio de otro proyecto no se nombra aquí
			data["tx"] = m.Tx
		}
	case issues.MoveRemoved:
		typ = QueueRemoved
	case issues.MoveUnmatched:
		typ, data["reason"] = QueueUnmatched, m.Reason
	case issues.MoveCapped:
		if m.Cap == nil {
			return
		}
		typ = QueueCapped
		data["declared_tokens"], data["max_tokens"] = m.Cap.Tokens, m.Cap.MaxTokens
		data["minutes"], data["max_minutes"], data["released"] = m.Cap.Minutes(), m.Cap.MaxMinutes, m.Released
	default:
		return
	}
	b.queueEmit(ctx, p, typ, m.By, m.Number, data)
}

// QueueExhausted avisa de un issue que agotó sus intentos (issues.Service.OnExhausted); agent es el nombre con que lo tuvo el
// último.
func (b Bridge) QueueExhausted(ctx context.Context, p conv.Project, number int, agent string, tries, max int) {
	b.queueEmit(ctx, p, QueueExhausted, uuid.Nil, number, map[string]any{"agent": agent, "tries": tries, "max_tries": max})
}

// QueueDrained avisa de que la cola se quedó sin tareas que repartir ni tomadas (issues.Service.OnDrained): solo cuántas. El
// mismo vaciado sale una vez aunque se reintente.
func (b Bridge) QueueDrained(ctx context.Context, p conv.Project, d issues.QueueDrain) error {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, p.ID)
	if !ok {
		return errors.New("webhooks: no se pudo leer el proyecto de la cola vaciada") // idioma: no
	}
	key := "jighub:" + QueueDrained + ":" + p.ID.String() + ":" + d.Since.UTC().Format(time.RFC3339Nano)
	ev := Event{ID: uuid.NewSHA1(uuid.NameSpaceURL, []byte(key)), Org: org, Project: full, Type: QueueDrained,
		Data: map[string]any{"done": d.Done, "exhausted": d.Exhausted, "url": b.S.ProjectURL(org, full, "/issues/cola")}}
	b.record(ctx, ev, nil, 0)
	b.S.Emit(ctx, ev)
	return nil
}

// AgentStuck avisa de que un agente dice que está atascado (issues.Service.OnStuck): quién y dónde mirarlo, sin su línea. since
// distingue un atasco del siguiente, así el mismo sale una vez.
func (b Bridge) AgentStuck(ctx context.Context, project, account uuid.UUID, agent string, since time.Time) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, project)
	if !ok {
		return
	}
	var actor string
	if u, err := b.S.q.GetUser(ctx, account); err == nil {
		actor = u.Handle
	}
	key := "jighub:" + AgentStuck + ":" + project.String() + ":" + account.String() + ":" + strings.ToLower(agent) + ":" +
		since.UTC().Format(time.RFC3339Nano)
	ev := Event{ID: uuid.NewSHA1(uuid.NameSpaceURL, []byte(key)), Org: org, Project: full, Type: AgentStuck, Actor: actor,
		Data: map[string]any{"agent": agent, "url": b.S.ProjectURL(org, full, "/enjambre")}}
	b.record(ctx, ev, &account, 0)
	b.S.Emit(ctx, ev)
}

// Por qué quedó parado un agente (`reason`).
const (
	StopPerHour  = "per_hour"
	StopMaxFiles = "max_files"
	StopBudget   = "budget"
	StopOffHours = "outside_hours"
	StopReverts  = "reverts" // la cola no le da tareas: le revirtieron demasiados cambios (internal/issues/cortacircuitos.go)
)

// AgentStop es una parada de agente: identificadores y el motivo. Sin las cifras del tope ni hasta cuándo: quien administra los
// webhooks no tiene por qué ser de quienes ven ese tope (quien responde por el agente, las dueñas de la organización y él).
type AgentStop struct {
	Agent  *uuid.UUID // nil: todos los del proyecto
	Reason string     // StopPerHour…
	Tx     uint64     // el cambio grande
	// Key distingue una parada de otra del mismo agente, proyecto y motivo: la misma sale una vez. Vacía, cada llamada es otra.
	Key string
}

// AgentOffHours es AgentStopped por el horario: una vez por cada rato fuera de él.
func (b Bridge) AgentOffHours(ctx context.Context, project, agent uuid.UUID, until time.Time) {
	b.AgentStopped(ctx, project, AgentStop{Agent: &agent, Reason: StopOffHours, Key: until.UTC().Format(time.RFC3339)})
}

// AgentStopped avisa en el proyecto de un agente parado.
func (b Bridge) AgentStopped(ctx context.Context, project uuid.UUID, x AgentStop) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, project)
	if !ok {
		return
	}
	data := map[string]any{"reason": x.Reason}
	ev := Event{Org: org, Project: full, Type: AgentStopped, Data: data}
	who := ""
	if x.Agent != nil {
		who = x.Agent.String()
		if u, err := b.S.q.GetUser(ctx, *x.Agent); err == nil {
			data["agent"] = u.Handle
		}
	}
	if x.Key != "" {
		ev.ID = uuid.NewSHA1(uuid.NameSpaceURL, []byte("jighub:"+AgentStopped+":"+project.String()+":"+who+":"+x.Reason+":"+x.Key))
	}
	page := "/issues/cola"
	if x.Tx > 0 {
		data["tx"], page = x.Tx, "/cambio/"+strconv.FormatUint(x.Tx, 10)
	}
	if x.Reason == StopBudget {
		page = "/gasto"
	}
	data["url"] = b.S.ProjectURL(org, full, page)
	b.record(ctx, ev, nil, x.Tx)
	b.S.Emit(ctx, ev)
}

// Package porque dice, por cada tarea libre de la cola, por qué no se la lleva ninguno de los agentes que han pedido hace
// poco. No decide nada: pregunta a lo mismo que mira el reparto (issues, horario, parada, presupuesto, topes) y lo pone en
// palabras. Solo lee: no anota quién pide, no dispara el cortacircuitos ni avisa a nadie.
package porque

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/horario"
	"jighub/internal/issues"
	"jighub/internal/parada"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/topesagente"
)

const (
	maxAskers = 50 // agentes que se miran
	maxOwn    = 10 // líneas con nombre por tarea

	nobodyAsked = "Ningún agente ha pedido tarea en las últimas 24 horas."
	couldTake   = "puede tomarla: la recibe cuando vuelva a pedir, si antes no le toca otra"
)

// Sources es lo que hace falta para explicar. Limits puede ser nil: sin topes por agente.
type Sources struct {
	Issues *issues.Service
	Q      store.Querier
	Authz  *authz.Authorizer
	Limits *topesagente.Service
}

// reason es un motivo ajeno a la tarea: entero para quien responde por el agente y, para los demás, sin nombres ni cifras y
// válido para uno o varios.
type reason struct{ full, short string }

type asker struct {
	taker issues.Taker
	mine  bool // quien mira puede saber su nombre y sus motivos
	gates []reason
}

// Explain devuelve los motivos de cada tarea libre de items (la cola, o parte de ella, como la da issues.Queue), por número. El
// primero de los que la frenan para todos no se repite: es issues.QueueItem.Waiting. Quien llama ya comprobó que viewer es
// miembro del proyecto. De un agente por el que viewer no responde no se dice el nombre ni el detalle.
func (s Sources) Explain(ctx context.Context, viewer authz.Actor, p store.Project, cp conv.Project, items []issues.QueueItem) (map[int][]string, error) {
	if !slices.ContainsFunc(items, func(i issues.QueueItem) bool { return i.Holder == "" }) {
		return nil, nil
	}
	// La parada y el presupuesto del proyecto frenan a todos.
	halted, err := s.braked(ctx, p, nil)
	if err != nil {
		return nil, err
	}
	asked, err := s.Issues.Askers(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	askers, err := s.askers(ctx, viewer, p, cp, asked[:min(len(asked), maxAskers)], halted != "")
	if err != nil {
		return nil, err
	}
	out := map[int][]string{}
	for _, i := range items {
		if i.Holder != "" {
			continue
		}
		var lines []string
		if stops := i.Stops(); len(stops) > 1 {
			for _, stop := range stops[1:] {
				lines = append(lines, "Además: "+strings.TrimSuffix(stop, ".")+".")
			}
		}
		if halted != "" {
			lines = append(lines, halted)
		}
		if len(askers) == 0 {
			lines = append(lines, nobodyAsked)
		}
		lines = append(lines, itemLines(i, askers, halted != "")...)
		if len(lines) > 0 {
			out[i.Number] = lines
		}
	}
	return out, nil
}

// itemLines son los motivos de una tarea: una línea por agente propio y, de los demás, cuántos hay por cada motivo.
func itemLines(i issues.QueueItem, askers []asker, halted bool) []string {
	var own, shorts []string
	others := map[string]int{}
	for _, a := range askers {
		var why []reason
		if m := i.Misfit(a.taker); m != "" {
			why = append(why, reason{m, m})
		}
		why = append(why, a.gates...)
		if len(why) == 0 {
			if halted || !i.TakeableBy(a.taker) {
				continue // lo que la frena vale para todos y ya se dice
			}
			why = []reason{{couldTake, "puede tomarla y aún no la ha recibido"}}
		}
		if a.mine {
			full := make([]string, len(why))
			for k, r := range why {
				full[k] = strings.TrimSuffix(r.full, ".")
			}
			own = append(own, "@"+a.taker.Agent+": "+strings.Join(full, "; ")+".")
			continue
		}
		for _, r := range why {
			if others[r.short] == 0 {
				shorts = append(shorts, r.short)
			}
			others[r.short]++
		}
	}
	if more := len(own) - maxOwn; more > 0 {
		own = append(own[:maxOwn], "Y "+strconv.Itoa(more)+" agentes tuyos más.")
	}
	for _, short := range shorts {
		who := "Un agente de otra persona"
		if n := others[short]; n > 1 {
			who = strconv.Itoa(n) + " agentes de otras personas"
		}
		own = append(own, who+": "+short+".")
	}
	return own
}

func (s Sources) askers(ctx context.Context, viewer authz.Actor, p store.Project, cp conv.Project, list []issues.Asker, halted bool) ([]asker, error) {
	if len(list) == 0 {
		return nil, nil
	}
	limits, err := s.Issues.QueueLimits(ctx, cp)
	if err != nil {
		return nil, err
	}
	stops, err := s.Issues.BreakerStops(ctx, cp)
	if err != nil {
		return nil, err
	}
	out := make([]asker, 0, len(list))
	for _, a := range list {
		var agent *store.User
		if a.Assignee != nil {
			u, err := s.Q.GetUser(ctx, *a.Assignee)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
			if err == nil {
				agent = &u
			}
		}
		// Como lo que Take sabe de quien pide: su cuenta y quién responde (cuenta para lo tomado y para los choques propios).
		t, user := a.Taker, a.User
		t.Assignee, t.Actor, t.Owner = a.Assignee, conv.Actor{UserID: &user}, owner(a.User, agent)
		mine, err := s.mine(ctx, viewer, a.User, agent)
		if err != nil {
			return nil, err
		}
		if s.shut(ctx, p, a.User, agent) {
			// No hay nada más que mirar; a quien no puede saber de ese agente no se le cuenta.
			if mine {
				out = append(out, asker{taker: t, mine: true, gates: []reason{{full: "perdió el acceso a este proyecto: no se le reparte"}}})
			}
			continue
		}
		gates, err := s.gates(ctx, p, t, agent, limits, stops, halted)
		if err != nil {
			return nil, err
		}
		out = append(out, asker{taker: t, mine: mine, gates: gates})
	}
	return out, nil
}

// shut dice si la cuenta con la que se pidió ya no puede trabajar en el proyecto (issues.Service.QueueAccess). La de un agente
// desactivado tiene su propio motivo en gates.
func (s Sources) shut(ctx context.Context, p store.Project, user uuid.UUID, agent *store.User) bool {
	if agent != nil && issues.AccountOff(*agent) {
		return false
	}
	return !s.Issues.QueueAccess.Works(ctx, user, p.ID)
}

// owner es a quién se le cuentan las tareas tomadas: quien responde por la cuenta que pidió o, si es una persona, ella.
func owner(user uuid.UUID, agent *store.User) uuid.UUID {
	switch {
	case agent == nil || agent.ID != user:
		return user
	case agent.ResponsibleUserID != nil:
		return *agent.ResponsibleUserID
	case agent.ResponsibleOrgID != nil:
		return *agent.ResponsibleOrgID
	}
	return user
}

// mine dice si viewer puede saber de ese agente: pidió con su cuenta, es el propio agente o responde por él.
func (s Sources) mine(ctx context.Context, viewer authz.Actor, user uuid.UUID, agent *store.User) (bool, error) {
	if viewer.IsAnonymous() {
		return false, nil
	}
	if viewer.ID == user || agent != nil && viewer.ID == agent.ID {
		return true, nil
	}
	if agent == nil || !viewer.IsHuman() || viewer.Token != nil && !s.Authz.Can(ctx, viewer, authz.AccountSessions, authz.UserRes(viewer.ID)) {
		return false, nil
	}
	responds, err := s.Authz.RespondsFor(ctx, viewer.ID, *agent)
	if err != nil || !responds {
		return false, err
	}
	return viewer.Token != nil || s.Authz.Can(ctx, viewer, authz.AgentManage, authz.AgentRes(*agent)), nil
}

// gates es lo que haría que Take no le diera nada a t, sea cual sea la tarea.
func (s Sources) gates(ctx context.Context, p store.Project, t issues.Taker, agent *store.User, limits issues.QueueLimits, stops []issues.BreakerStop, halted bool) ([]reason, error) {
	var out []reason
	if agent != nil {
		if issues.AccountOff(*agent) {
			return []reason{{"su cuenta está desactivada", "con la cuenta desactivada"}}, nil
		}
		if agent.PausedAt.Valid {
			out = append(out, reason{"está en pausa", "en pausa"})
		}
		closed, err := horario.Check(ctx, s.Q, agent.ID, s.Issues.Now())
		if err != nil {
			return nil, err
		}
		if closed != nil {
			out = append(out, reason{closed.Error(), "fuera de su horario"})
		}
		if s.Limits != nil {
			st, err := s.Limits.State(ctx, agent.ID, t.Agent, s.Limits.Clock())
			if err != nil {
				return nil, err
			}
			if st.Stopped() {
				out = append(out, reason{st.Motivo(), "con un tope de agente alcanzado"})
			}
		}
	}
	if k := slices.IndexFunc(stops, func(b issues.BreakerStop) bool {
		return strings.EqualFold(b.Agent, t.Agent) || b.Account != nil && t.Assignee != nil && *b.Account == *t.Assignee
	}); k >= 0 {
		out = append(out, reason{"frenado por el cortacircuitos: " + stops[k].Changes(), "con el cortacircuitos puesto"})
	}
	// Con el proyecto parado ya se ha dicho arriba: lo del agente no se puede separar.
	if !halted && t.Assignee != nil {
		why, err := s.braked(ctx, p, t.Assignee)
		if err != nil {
			return nil, err
		}
		if why != "" {
			out = append(out, reason{why, "con la parada puesta o el presupuesto agotado"})
		}
	}
	held, err := s.Q.QueueHeld(ctx, store.QueueHeldParams{ProjectID: p.ID, Agent: t.Agent, Owner: t.Owner})
	if err != nil {
		return nil, err
	}
	var full *tope.Lleno
	if err := issues.HeldLimit(held, limits, t.Agent, limits.PerAgent); errors.As(err, &full) {
		out = append(out, reason{full.Error(), "con el máximo de tareas tomadas a la vez"})
	}
	return out, nil
}

// braked es el texto de la parada o del presupuesto que frenan al agente (o, sin agente, al proyecto); "" si ninguno.
func (s Sources) braked(ctx context.Context, p store.Project, agent *uuid.UUID) (string, error) {
	if s.Issues.Brake == nil {
		return "", nil
	}
	err := s.Issues.Brake(ctx, p.ID, agent)
	var stopped *parada.Stopped
	var spent *presupuesto.Braked
	switch {
	case errors.As(err, &stopped):
		return stopped.Error(), nil
	case errors.As(err, &spent):
		return spent.Error(), nil
	}
	return "", err
}

package api

// La cola de todos los proyectos de quien llama (docs/diseno/COLA-DE-AGENTES.md): GET /api/v1/user/queue y
// POST /api/v1/user/queue/next. No hay un reparto aparte: se miran los proyectos en los que podría tomar, se ordenan por lo que
// saldría primero en cada uno y se toma en ese proyecto como si lo pidiera allí, con sus permisos, topes, horario y presupuesto.

import (
	"context"
	"errors"
	"fmt"
	"jighub/internal/textos"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/horario"
	"jighub/internal/issues"
	"jighub/internal/parada"
	"jighub/internal/presupuesto"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

type userQueueItemJSON struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	queueItemJSON
}

type userQueueTakenJSON struct {
	queueTakenJSON
	Org     string             `json:"org,omitempty"`
	Project string             `json:"project,omitempty"`
	Skipped []queueSkippedJSON `json:"skipped,omitempty"` // proyectos con algo para ti que ahora no te lo dan
}

type queueSkippedJSON struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	Code    string `json:"code"` // queue_limit | budget_exhausted | agent_stopped | rules | queue_paused | reverted_too_often | not_for_you
	Reason  string `json:"reason"`
}

// queuePlace es un proyecto cuya cola puede mirar quien llama.
type queuePlace struct {
	org store.Organization
	p   store.Project
}

func (x queuePlace) conv() conv.Project {
	return conv.Project{ID: x.p.ID, OrgID: x.org.ID, OrgSlug: x.org.Slug, Slug: x.p.Slug}
}

// queuePlaces son los proyectos con algo en la cola que ve el token, de los que es miembro, con los issues encendidos, sin
// archivar y sin que la política de la organización le cierre el paso.
func (a *API) queuePlaces(ctx context.Context, c caller) ([]queuePlace, error) {
	ids, err := a.iss.Issues.QueuedProjects(ctx)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	queued := map[uuid.UUID]bool{}
	for _, id := range ids {
		queued[id] = true
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		return nil, err
	}
	var out []queuePlace
	orgs := map[uuid.UUID]store.Organization{}
	for _, p := range visible {
		if !queued[p.ID] || p.ArchivedAt.Valid || p.JigdDoubtMs != nil || secciones.Off(p, secciones.Issues) {
			continue
		}
		if !a.can(ctx, c, authz.ProjectRead, p) || !a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) {
			continue
		}
		if c.token != nil {
			shut, err := a.d.Authz.SSOShutsToken(ctx, c.actor, p.OrgID)
			if err != nil {
				return nil, err
			}
			cut, err := a.d.Authz.TokenCut(ctx, c.actor, p.OrgID)
			if err != nil {
				return nil, err
			}
			if shut || cut {
				continue
			}
		}
		org, found := orgs[p.OrgID]
		if !found {
			if org, err = a.d.Q.GetOrg(ctx, p.OrgID); err != nil {
				return nil, err
			}
			orgs[p.OrgID] = org
		}
		out = append(out, queuePlace{org: org, p: p})
	}
	return out, nil
}

// mayTake son las puertas de participación que gateWrite pasa en una ruta de proyecto, sin contestar: aquí un no solo salta ese
// proyecto. El contexto que devuelve es con el que se toma.
func (a *API) mayTake(ctx context.Context, c caller, u store.User, p store.Project) (context.Context, string, error) {
	if a.com.Com == nil {
		return ctx, "", nil
	}
	if c.actor.Kind == "agent" {
		if err := a.com.Com.AgentReach(ctx, u, p.OrgID); community.IsUser(err) {
			return ctx, err.Error(), nil
		} else if err != nil {
			return ctx, "", err
		}
	}
	if blocked, err := a.com.Com.BlockedInProject(ctx, p.ID, u); err != nil {
		return ctx, "", err
	} else if blocked {
		return ctx, blockedMessage, nil
	}
	var member, maintainer bool
	if a.com.Access != nil {
		member, maintainer = a.com.Access(ctx, u, p)
	}
	// Como en gateWrite: un token que no llega a los ajustes no hereda lo de quien mantiene.
	if maintainer && !a.can(ctx, c, authz.ProjectSettings, p) {
		mine := authz.ActorOf(u)
		mine.Admin = false
		maintainer, member = false, a.d.Authz.Member(ctx, mine, authz.ProjectRes(p))
	}
	if maintainer {
		return conv.WithModerator(ctx), "", nil
	}
	if err := a.com.Com.GateAs(ctx, p, u, community.ActComment, member); community.IsUser(err) {
		return ctx, err.Error(), nil
	} else if err != nil {
		return ctx, "", err
	}
	return ctx, "", nil
}

func (a *API) userQueueList(w http.ResponseWriter, r *http.Request, c caller) {
	if !c.actor.Token.Carries(authz.ProjectRead) {
		a.deny(w, r, c, authz.ProjectRead, "user", c.actor.Handle)
		return
	}
	ctx := r.Context()
	agent := strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("agent")), "@")
	if c.actor.Kind == "agent" {
		agent = c.actor.Handle
	}
	places, err := a.queuePlaces(ctx, c)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	type row struct {
		view     userQueueItemJSON
		priority int
	}
	var rows []row
	type queued struct {
		queuePlace
		items []issues.QueueItem
	}
	queues := map[string]queued{}
	for _, x := range places {
		items, err := a.iss.Issues.Queue(ctx, x.conv())
		if err != nil {
			a.failQueue(w, err)
			return
		}
		queues[x.org.Slug+"/"+x.p.Slug] = queued{x, items}
		for _, i := range items {
			// Lo que tienen los agentes de otros no es «mi» cola; con `agent`, tampoco lo de mis otros agentes.
			if i.Holder != "" && (i.HolderOwner == nil || *i.HolderOwner != c.payer || agent != "" && !strings.EqualFold(i.Holder, agent)) {
				continue
			}
			rows = append(rows, row{userQueueItemJSON{Org: x.org.Slug, Project: x.p.Slug, queueItemJSON: queueItemView(i)}, i.Priority})
		}
	}
	// Primero lo que ya se tiene; después lo libre, por prioridad y antigüedad.
	slices.SortStableFunc(rows, func(x, y row) int {
		if held := x.view.Agent != ""; held != (y.view.Agent != "") {
			if held {
				return -1
			}
			return 1
		}
		if x.priority != y.priority {
			return y.priority - x.priority
		}
		return x.view.AddedAt.Compare(y.view.AddedAt)
	})
	out := make([]userQueueItemJSON, len(rows))
	for k, x := range rows {
		out[k] = x.view
	}
	key := func(i userQueueItemJSON) string { return i.Org + "/" + i.Project + "#" + strconv.Itoa(i.Number) }
	page, good := paginate(w, r, out, key, seqKey)
	if !good {
		return
	}
	// Los motivos, solo de los proyectos que salen en esta página y una vez por cada uno.
	why := map[string]map[int][]string{}
	for k := range page.Data {
		row := &page.Data[k]
		if row.Agent != "" {
			continue
		}
		name := row.Org + "/" + row.Project
		if _, asked := why[name]; !asked {
			x := queues[name]
			why[name] = a.queueWhy(ctx, c, x.p, x.conv(), x.items)
		}
		row.Reasons = why[name][row.Number]
	}
	ok(w, page)
}

func (a *API) userQueueTake(w http.ResponseWriter, r *http.Request, c caller) {
	if !c.actor.Token.Carries(authz.ProjectComment) {
		a.deny(w, r, c, authz.ProjectComment, "user", c.actor.Handle)
		return
	}
	var in queueTakeIn
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	if in.Under != 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "«under» es el número de un issue: pídelo en la cola de su proyecto.")
		return
	}
	ctx := r.Context()
	t, err := a.iss.Issues.QueueTaker(ctx, c.convActor(), c.payer, in.Agent)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	t, err = a.declared(ctx, t, in)
	if err == nil && (in.Max < 0 || in.Max > issues.QueueAgentMax) {
		err = issues.ErrQueueMax
	}
	if err != nil {
		a.failQueue(w, err)
		return
	}
	// Lo que es del agente y no de un proyecto se dice antes, haya o no algo que repartir.
	if t.Assignee != nil {
		if err := parada.Agent(ctx, a.d.Q, *t.Assignee); err != nil {
			a.failQueue(w, err)
			return
		}
		if a.agentLimits != nil {
			st, err := a.agentLimits.State(ctx, *t.Assignee, t.Agent, a.agentLimits.Clock())
			if err != nil {
				a.failQueue(w, err)
				return
			}
			if st.Stopped() {
				fail(w, http.StatusForbidden, "agent_stopped", st.Motivo())
				return
			}
		}
		closed, err := horario.Check(ctx, a.d.Q, *t.Assignee, a.iss.Issues.Now())
		if err != nil {
			a.failQueue(w, err)
			return
		}
		if closed != nil {
			a.offHours(ctx, c, t, closed.Until)
			a.failQueue(w, closed)
			return
		}
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	places, err := a.queuePlaces(ctx, c)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	type candidate struct {
		queuePlace
		priority  int
		addedAt   time.Time
		postponed bool // solo tiene para t algo que comparte carpetas con alguien
	}
	var all []candidate
	var paused, notMine []queueSkippedJSON
	held := 0
	said := a.inAccountLanguage(ctx, r, c) // por qué no hay nada, en el idioma de quien pide
	for _, x := range places {
		if !a.can(ctx, c, authz.ProjectComment, x.p) {
			continue
		}
		// También donde no le toque nada: así se sabe que pidió. Si no se anota, se reparte igual.
		if err := a.iss.Issues.QueueAsked(ctx, x.conv(), t); err != nil {
			slog.WarnContext(ctx, "cola: no se pudo anotar quién pide", "proyecto", x.p.Slug, "error", err)
		}
		items, err := a.iss.Issues.Queue(ctx, x.conv())
		if err != nil {
			a.failQueue(w, err)
			return
		}
		held += heldByClash(items, t)
		if why := notForYou(said, items, t); why != "" {
			notMine = append(notMine, queueSkippedJSON{Org: x.org.Slug, Project: x.p.Slug, Code: "not_for_you", Reason: why})
		}
		// Con el reparto pausado no sale nada: se dice, para que no parezca que la cola está vacía.
		if k := slices.IndexFunc(items, func(i issues.QueueItem) bool { return i.Paused && i.Holder == "" }); k >= 0 {
			paused = append(paused, queueSkippedJSON{Org: x.org.Slug, Project: x.p.Slug, Code: "queue_paused", Reason: items[k].Waiting()})
		}
		// Como Take: primero lo que no choca.
		k := slices.IndexFunc(items, func(i issues.QueueItem) bool { return i.TakeableBy(t) && !i.Postponed(t) })
		postponed := k < 0
		if postponed {
			k = slices.IndexFunc(items, func(i issues.QueueItem) bool { return i.TakeableBy(t) })
		}
		if k >= 0 {
			all = append(all, candidate{x, items[k].Priority, items[k].AddedAt, postponed})
		}
	}
	slices.SortStableFunc(all, func(x, y candidate) int {
		if x.postponed != y.postponed {
			if x.postponed {
				return 1
			}
			return -1
		}
		if x.priority != y.priority {
			return y.priority - x.priority
		}
		return x.addedAt.Compare(y.addedAt)
	})
	out := userQueueTakenJSON{queueTakenJSON: queueTakenJSON{Rules: rulesJSON(t.Rules)}, Skipped: paused}
	skip := func(x candidate, code, reason string) {
		out.Skipped = append(out.Skipped, queueSkippedJSON{Org: x.org.Slug, Project: x.p.Slug, Code: code, Reason: reason})
	}
	for _, x := range all {
		takeCtx, no, err := a.mayTake(ctx, c, u, x.p)
		if err != nil {
			a.failQueue(w, err)
			return
		}
		if no != "" {
			skip(x, "rules", no)
			continue
		}
		cp := x.conv()
		limits, err := a.iss.Issues.QueueLimits(ctx, cp)
		if err != nil {
			a.failQueue(w, err)
			return
		}
		tk := t
		if in.Max <= limits.PerAgent { // un tope propio mayor que el del proyecto no cambia nada
			tk.Max = in.Max
		}
		got, err := a.iss.Issues.Take(takeCtx, cp, tk)
		var braked *presupuesto.Braked
		var stopped *parada.Stopped
		var drained *issues.QueuePaused
		var reverted *issues.BreakerStopped
		switch {
		case errors.As(err, &reverted): // en ese proyecto le revirtieron demasiado; en los demás puede seguir
			skip(x, "reverted_too_often", reverted.Error())
		case errors.As(err, &drained): // se pausó entre mirar y tomar
			skip(x, "queue_paused", drained.Error())
		case errors.As(err, &stopped): // ese proyecto está parado; en los demás puede seguir
			skip(x, parada.Code, stopped.Reason)
		case errors.Is(err, issues.ErrQueueLimit):
			skip(x, "queue_limit", err.Error())
		case errors.As(err, &braked):
			skip(x, "budget_exhausted", braked.Reason)
		case err != nil:
			a.failQueue(w, err)
			return
		case got != nil: // nil: otro llegó antes
			takeCtx = a.inAccountLanguage(takeCtx, r, c) // el encargo, en el idioma de quien lo recibe
			out.queueTakenJSON = a.takenView(takeCtx, x.org, x.p, t.Agent, got)
			out.Rules = rulesJSON(t.Rules)
			a.deliverContext(takeCtx, c, x.org, x.p, got, &out.queueTakenJSON)
			a.deliverRetry(takeCtx, c, x.p, got, &out.queueTakenJSON)
			a.deliverAnswers(takeCtx, c, x.org, x.p, got, &out.queueTakenJSON)
			a.deliverSwarmNotes(takeCtx, c, x.org, x.p, got, &out.queueTakenJSON)
			out.Org, out.Project = x.org.Slug, x.p.Slug
			ok(w, out)
			return
		}
	}
	out.ClashWaiting = held
	// Sin nada que dar, también por qué no lo que está libre; del proyecto que ya dijo otra cosa, no se repite.
	for _, x := range notMine {
		if !slices.ContainsFunc(out.Skipped, func(s queueSkippedJSON) bool { return s.Org == x.Org && s.Project == x.Project }) {
			out.Skipped = append(out.Skipped, x)
		}
	}
	ok(w, out)
}

// notForYou es por qué lo libre de una cola no es para t, con los motivos del `idle` de su proyecto (issues.WhyNot); "" si nada
// lo frena. Lo que espera por choque ya va en clash_waiting.
func notForYou(ctx context.Context, items []issues.QueueItem, t issues.Taker) string {
	free := slices.DeleteFunc(slices.Clone(items), func(i issues.QueueItem) bool { return i.Holder != "" || i.HeldByClash(t) })
	var out []string
	for _, x := range issues.WhyNot(free, t) {
		numbers := make([]string, len(x.Numbers))
		for k, n := range x.Numbers {
			numbers[k] = "#" + strconv.Itoa(n)
		}
		out = append(out, fmt.Sprintf("%d %s (%s)", x.Count, textos.ColaSinTareaMotivo(ctx, x.Reason), strings.Join(numbers, ", ")))
	}
	return strings.Join(out, "; ")
}

// offHours dice (issues.Service.OnOffHours), en cada proyecto donde había algo que darle, que el agente pidió fuera de horario.
// No cambia la respuesta: un fallo se apunta.
func (a *API) offHours(ctx context.Context, c caller, t issues.Taker, until time.Time) {
	if a.iss.Issues.OnOffHours == nil {
		return
	}
	places, err := a.queuePlaces(ctx, c)
	if err != nil {
		slog.WarnContext(ctx, "cola: no se pudo avisar de un agente fuera de horario", "error", err)
		return
	}
	for _, x := range places {
		if !a.can(ctx, c, authz.ProjectComment, x.p) {
			continue
		}
		items, err := a.iss.Issues.Queue(ctx, x.conv())
		if err != nil {
			slog.WarnContext(ctx, "cola: no se pudo avisar de un agente fuera de horario", "proyecto", x.p.Slug, "error", err)
			continue
		}
		if slices.ContainsFunc(items, func(i issues.QueueItem) bool { return i.TakeableBy(t) }) {
			a.iss.Issues.OnOffHours(ctx, x.conv(), *t.Assignee, until)
		}
	}
}

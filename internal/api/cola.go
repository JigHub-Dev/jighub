package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/horario"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// La cola de trabajo para agentes (docs/diseno/COLA-DE-AGENTES.md). La ven los miembros del proyecto. Tomar, renovar y soltar
// piden `project.comment` en el token y ser miembro; poner y sacar, `project.land` y ser una persona: lo que escribe un
// desconocido no llega a un agente sin que alguien lo decida.

func (a *API) registerQueue(b string) {
	a.handle("GET "+b+"/queue", a.need(a.queueList))
	a.handle("POST "+b+"/queue/next", a.need(a.queueTake))
	a.handle("PUT "+b+"/issues/{number}/queue", a.need(a.queuePut))
	a.handle("DELETE "+b+"/issues/{number}/queue", a.need(a.queueRemove))
	a.handle("POST "+b+"/issues/{number}/queue/renew", a.need(a.queueRenew))
	a.handle("POST "+b+"/issues/{number}/queue/release", a.need(a.queueRelease))
}

type queueItemJSON struct {
	Number        int        `json:"number"`
	Title         string     `json:"title"`
	HiddenText    bool       `json:"hidden_text,omitempty"`
	Priority      string     `json:"priority"` // alta | normal | baja
	AddedBy       string     `json:"added_by,omitempty"`
	AddedAt       time.Time  `json:"added_at"`
	Agent         string     `json:"agent,omitempty"` // quién lo tiene; sin él está libre
	TakenAt       *time.Time `json:"taken_at,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	Waiting       string     `json:"waiting,omitempty"` // por qué, libre, no se reparte
	ReleasedBy    string     `json:"released_by,omitempty"`
	ReleaseReason string     `json:"release_reason,omitempty"`
}

type queueTakeIn struct {
	// Agent es el nombre con que trabajas (JIG_AGENT). Con un token de agente sobra.
	Agent string `json:"agent,omitempty"`
}

type queueTakenJSON struct {
	Taken      bool       `json:"taken"` // falso: no hay nada que puedas tomar ahora
	Number     int        `json:"number,omitempty"`
	Title      string     `json:"title,omitempty"`
	HiddenText bool       `json:"hidden_text,omitempty"` // se quitó del encargo algo que la web no enseña
	Agent      string     `json:"agent,omitempty"`
	URL        string     `json:"url,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	Brief      string     `json:"brief,omitempty"` // el encargo: qué hacer y, como datos, el título y la descripción
}

type queueRenewedJSON struct {
	Number    int       `json:"number"`
	ExpiresAt time.Time `json:"expires_at"`
}

type queueReleaseIn struct {
	// Agent: el nombre con que lo tomaste. Una persona que gestiona issues lo omite para soltar lo de cualquiera.
	Agent  string `json:"agent,omitempty"`
	Reason string `json:"reason"` // hasta 200 caracteres
}

type queuePutIn struct {
	Priority string `json:"priority,omitempty"` // alta | normal (por defecto) | baja
}

func (a *API) failQueue(w http.ResponseWriter, err error) {
	var closed *horario.Closed
	switch {
	case errors.As(err, &closed):
		failDetails(w, http.StatusForbidden, "outside_hours", closed.Error(), map[string]any{"until": closed.Until.Format(time.RFC3339)})
	case errors.Is(err, issues.ErrQueueAgent):
		fail(w, http.StatusUnprocessableEntity, "invalid_agent", err.Error())
	case errors.Is(err, issues.ErrQueueReason), errors.Is(err, issues.ErrPriority):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, issues.ErrQueueLimit):
		fail(w, http.StatusConflict, "queue_limit", err.Error())
	case errors.Is(err, issues.ErrQueueFull):
		fail(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, issues.ErrNotHolder):
		fail(w, http.StatusConflict, "not_holder", err.Error())
	case errors.Is(err, issues.ErrNotQueued):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	default:
		a.failIssue(w, err)
	}
}

// queueFor resuelve el proyecto y deja pasar solo a sus miembros: la cola dice quién trabaja en qué. Un proyecto que no se
// puede leer responde 404.
func (a *API) queueFor(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, conv.Project, bool) {
	org, p, cp, good := a.projectFor(w, r, c)
	if good && !a.d.Authz.Member(r.Context(), c.actor, authz.ProjectRes(p)) {
		fail(w, http.StatusForbidden, "forbidden", "La cola y las preguntas de un proyecto son de sus miembros.")
		good = false
	}
	return org, p, cp, good
}

// queueWorker es queueFor para quien toma, renueva o suelta: el permiso de escribir en issues y sin bloqueo.
func (a *API) queueWorker(w http.ResponseWriter, r *http.Request, c caller) (*http.Request, store.Organization, store.Project, conv.Project, bool) {
	org, p, cp, good := a.queueFor(w, r, c)
	if !good {
		return r, org, p, cp, false
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return r, org, p, cp, false
	}
	r, good = a.gateWrite(w, r, c, p, community.ActComment)
	return r, org, p, cp, good
}

// queueManager es para poner y sacar: una persona que gestiona issues.
func (a *API) queueManager(w http.ResponseWriter, r *http.Request, c caller) (*http.Request, conv.Project, int, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return r, cp, 0, false
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return r, cp, 0, false
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Solo una persona pone o saca issues de la cola.")
		return r, cp, 0, false
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return r, cp, 0, false
	}
	n, good := a.issueNumber(w, r)
	return r, cp, n, good
}

func (a *API) queueList(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.queueFor(w, r, c)
	if !good {
		return
	}
	items, err := a.iss.Issues.Queue(r.Context(), cp)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	out := make([]queueItemJSON, len(items))
	for k, i := range items {
		j := queueItemJSON{Number: i.Number, Title: i.Title, HiddenText: hiddenLines(i.Title), Priority: issues.PriorityLabel(i.Priority),
			AddedBy: i.AddedBy, AddedAt: i.AddedAt, Agent: i.Holder, Waiting: i.Waiting(), ReleasedBy: i.ReleasedBy, ReleaseReason: i.ReleaseReason}
		if i.Holder != "" {
			taken, expires := i.TakenAt, i.ExpiresAt
			j.TakenAt, j.ExpiresAt = &taken, &expires
		}
		out[k] = j
	}
	if page, good := paginate(w, r, out, func(i queueItemJSON) string { return strconv.Itoa(i.Number) }, seqKey); good {
		ok(w, page)
	}
}

func (a *API) queueTake(w http.ResponseWriter, r *http.Request, c caller) {
	r, org, p, cp, good := a.queueWorker(w, r, c)
	if !good {
		return
	}
	var in queueTakeIn
	if r.ContentLength != 0 && !readJSON(w, r, &in) { // un token de agente no tiene nada que decir
		return
	}
	ctx := r.Context()
	t, err := a.iss.Issues.QueueTaker(ctx, c.convActor(), c.payer, in.Agent)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	got, err := a.iss.Issues.Take(ctx, cp, t)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	if got == nil {
		ok(w, queueTakenJSON{})
		return
	}
	url := a.base(org, p) + "/issues/" + strconv.Itoa(got.Issue.Number)
	var tests jigd.Pruebas
	if a.iss.Tests != nil {
		tests = a.iss.Tests(ctx, p)
	}
	e := issues.Brief(ctx, t.Agent, p.JigdProject, url, got.Issue, got.Body, tests)
	title, hidden := issues.VisibleLine(got.Issue.Title)
	until := got.Until
	ok(w, queueTakenJSON{Taken: true, Number: got.Issue.Number, Title: title, HiddenText: hidden || e.HiddenBody || e.HiddenOther,
		Agent: t.Agent, URL: url, ExpiresAt: &until, Brief: e.Text})
}

func (a *API) queuePut(w http.ResponseWriter, r *http.Request, c caller) {
	r, cp, n, good := a.queueManager(w, r, c)
	if !good {
		return
	}
	var in queuePutIn
	if !readJSON(w, r, &in) {
		return
	}
	priority, err := issues.ParsePriority(in.Priority)
	if err == nil {
		err = a.iss.Issues.Enqueue(r.Context(), cp, n, c.actor.ID, priority)
	}
	if err != nil {
		a.failQueue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) queueRemove(w http.ResponseWriter, r *http.Request, c caller) {
	r, cp, n, good := a.queueManager(w, r, c)
	if !good {
		return
	}
	if err := a.iss.Issues.Dequeue(r.Context(), cp, n, c.convActor()); err != nil {
		a.failQueue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) queueRenew(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, _, cp, good := a.queueWorker(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	var in queueTakeIn
	if r.ContentLength != 0 && !readJSON(w, r, &in) { // un token de agente no tiene nada que decir
		return
	}
	ctx := r.Context()
	t, err := a.iss.Issues.QueueTaker(ctx, c.convActor(), c.payer, in.Agent)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	until, err := a.iss.Issues.RenewTaken(ctx, cp, n, t)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	ok(w, queueRenewedJSON{Number: n, ExpiresAt: until})
}

func (a *API) queueRelease(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, p, cp, good := a.queueWorker(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	var in queueReleaseIn
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	// Sin nombre, una persona que gestiona issues suelta lo de cualquiera; con nombre, solo lo que tomó con él.
	by := issues.Releaser{User: c.actor.ID, Agent: in.Agent, Force: in.Agent == "" && c.actor.IsHuman() && a.can(ctx, c, authz.ProjectLand, p)}
	if c.actor.Kind == "agent" && by.Agent == "" {
		by.Agent = c.actor.Handle
	}
	if err := a.iss.Issues.Release(ctx, cp, n, c.convActor(), by, in.Reason); err != nil {
		a.failQueue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

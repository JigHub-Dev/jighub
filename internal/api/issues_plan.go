package api

// Un plan de una vez: el issue padre y sus tareas con orden, dependencias, etiquetas y sitio en la cola, todo o nada
// (issues.CreatePlan), y en qué va cada una. Los permisos son los de crear cada cosa a mano: abrir el issue (project.comment),
// relacionarlo y clasificarlo (project.land) y, para la cola, ser una persona.
//
//	POST .../issues/plan           {"title": "...", "tasks": [{"id": "a", "title": "...", "blocked_by": ["b"], "queue": true}]}
//	POST .../issues/{number}/plan  {"tasks": [...]}   reparte uno que ya existe
//	GET  .../issues/{number}/plan

import (
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/issues"
)

// issuePlanMaxBody es lo que puede pesar el plan entero.
const issuePlanMaxBody = 1 << 20

type planTaskIn struct {
	// ID es el nombre de la tarea dentro del plan, el que usan las demás en blocked_by.
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	BlockedBy []string `json:"blocked_by,omitempty"` // id de otras tareas del plan
	Queue     bool     `json:"queue,omitempty"`      // entra en la cola de agentes; solo si lo manda una persona
	Priority  string   `json:"priority,omitempty"`   // alta | normal (por defecto) | baja; solo con queue
	Needs     []string `json:"needs,omitempty"`      // lo que pide saber; sin queue queda apuntado para cuando se encole
	Folders   []string `json:"folders,omitempty"`    // carpetas que toca; igual
	Size      string   `json:"size,omitempty"`       // talla: pequeña | mediana | grande; igual
	Level     string   `json:"level,omitempty"`      // nivel mínimo: bajo | medio | alto; igual
}

type issuePlanIn struct {
	Title     string       `json:"title"`
	Body      string       `json:"body,omitempty"`
	Labels    []string     `json:"labels,omitempty"`
	Milestone string       `json:"milestone,omitempty"` // título; va en el padre y en las tareas
	Tasks     []planTaskIn `json:"tasks"`
}

// issueSplitIn son las tareas en que se reparte un issue que ya existe.
type issueSplitIn struct {
	Milestone string       `json:"milestone,omitempty"` // título; sin él, las tareas heredan el del issue
	Tasks     []planTaskIn `json:"tasks"`
}

type planTaskOut struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	Queued bool   `json:"queued,omitempty"`
	URL    string `json:"url"`
}

type issuePlanOut struct {
	Number int           `json:"number"` // el issue padre
	URL    string        `json:"url"`
	Tasks  []planTaskOut `json:"tasks"`
}

type planStepJSON struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	HiddenText bool   `json:"hidden_text,omitempty"`
	State      string `json:"state"` // done | discarded | in_progress | blocked | failed | pending
	BlockedBy  []int  `json:"blocked_by,omitempty"`
	Agent      string `json:"agent,omitempty"`   // quién la tiene tomada (solo miembros)
	Queued     bool   `json:"queued,omitempty"`  // solo miembros
	Tries      int    `json:"tries,omitempty"`   // intentos sin éxito (solo miembros)
	Waiting    string `json:"waiting,omitempty"` // en la cola y libre, por qué no se reparte (solo miembros)
	// Saved: lo que lleva hecho quien la tiene (solo miembros). ClosedByTx: el @N que la cerró.
	Saved      *queueSavedJSON `json:"saved,omitempty"`
	ClosedByTx uint64          `json:"closed_by_tx,omitempty"`
}

type issuePlanProgressJSON struct {
	Number     int            `json:"number"`
	Total      int            `json:"total"`
	Done       int            `json:"done"`
	InProgress int            `json:"in_progress"`
	Blocked    int            `json:"blocked"`
	Failed     int            `json:"failed"`
	Pending    int            `json:"pending"`
	Discarded  int            `json:"discarded"`
	Tasks      []planStepJSON `json:"tasks"`
	Truncated  bool           `json:"truncated,omitempty"`
	// Paused: la pausa que alcanza a este plan, suya o de un issue de arriba (solo miembros).
	Paused *planPauseJSON `json:"paused,omitempty"`
}

// issuePlanCreate: POST /issues/plan.
func (a *API) issuePlanCreate(w http.ResponseWriter, r *http.Request, c caller) {
	a.planCreate(w, r, c, false)
}

// issueSplit: POST /issues/{number}/plan.
func (a *API) issueSplit(w http.ResponseWriter, r *http.Request, c caller) {
	a.planCreate(w, r, c, true)
}

func (a *API) planCreate(w http.ResponseWriter, r *http.Request, c caller, split bool) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	for _, act := range []authz.Action{authz.ProjectComment, authz.ProjectLand} {
		if !a.can(r.Context(), c, act, p) {
			a.deny(w, r, c, act, "project", p.ID.String())
			return
		}
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	under := 0
	var body issuePlanIn
	if split {
		if under, good = a.issueNumber(w, r); !good {
			return
		}
		var in issueSplitIn
		if !readBody(w, r, &in, bodyRules{max: issuePlanMaxBody, strict: true}) {
			return
		}
		body.Milestone, body.Tasks = in.Milestone, in.Tasks
	} else if !readBody(w, r, &body, bodyRules{max: issuePlanMaxBody, strict: true}) {
		return
	}
	ctx := r.Context()
	if !a.catalog(ctx, c, p).BlankEnabled {
		fail(w, http.StatusUnprocessableEntity, "template_required", "Este proyecto exige una plantilla para abrir issues: un plan no la lleva, así que abre cada issue con la suya.")
		return
	}
	in := issues.PlanInput{Under: under, Title: body.Title, Body: body.Body, Labels: body.Labels}
	for _, t := range body.Tasks {
		in.Tasks = append(in.Tasks, issues.PlanTask{ID: t.ID, Title: t.Title, Body: t.Body, Labels: t.Labels, BlockedBy: t.BlockedBy, Queue: t.Queue, Priority: t.Priority, Needs: t.Needs,
			Folders: t.Folders, Size: t.Size, Level: t.Level})
	}
	if in.Queued() && !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Solo una persona pone, ordena o saca issues de la cola. Manda las tareas sin `queue` ni `priority` "+
			"(`needs`, `folders`, `size` y `level` quedan apuntados) y una persona las pondrá en la cola. No se creó nada.")
		return
	}
	if body.Milestone != "" {
		m, err := a.milestoneByTitle(ctx, cp, body.Milestone)
		if err != nil {
			a.failIssue(w, err)
			return
		}
		in.MilestoneID = &m.ID
	}
	made, err := a.iss.Issues.CreatePlan(ctx, cp, c.convActor(), in)
	if err != nil {
		a.failPlan(w, err)
		return
	}
	base := a.base(org, p) + "/issues/"
	out := issuePlanOut{Number: made.Parent, URL: base + strconv.Itoa(made.Parent), Tasks: []planTaskOut{}}
	for _, t := range made.Tasks {
		out.Tasks = append(out.Tasks, planTaskOut{ID: t.ID, Number: t.Number, Queued: t.Queued, URL: base + strconv.Itoa(t.Number)})
	}
	created(w, out)
}

func (a *API) failPlan(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, issues.ErrPlan):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error()+". No se creó nada.")
	case errors.Is(err, issues.ErrQueuePerson):
		fail(w, http.StatusForbidden, "forbidden", err.Error()+". No se creó nada.")
	default:
		a.failQueue(w, err)
	}
}

// issuePlanProgress: GET /issues/{number}/plan. Lo de la cola (quién la tiene, intentos, fallada) solo para miembros.
func (a *API) issuePlanProgress(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	member := a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p))
	g, err := a.iss.Issues.Progress(ctx, cp, n, member)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := issuePlanProgressJSON{Number: n, Total: g.Total, Done: g.Done, InProgress: g.Doing, Blocked: g.Blocked, Failed: g.Failed,
		Pending: g.Pending, Discarded: g.Discarded, Tasks: []planStepJSON{}, Truncated: g.More}
	for _, st := range g.Steps {
		step := planStepJSON{Number: st.Number, Title: st.Title, HiddenText: hiddenLines(st.Title), State: st.State,
			BlockedBy: st.BlockedBy, Agent: st.Agent, Queued: st.Queued, Tries: st.Tries, Waiting: st.Waiting, ClosedByTx: st.ClosedByTx}
		if w := st.Saved; !w.Empty() {
			at := w.At
			step.Saved = &queueSavedJSON{Done: w.Done, Remaining: w.Remaining, Where: w.Where, At: &at}
		}
		out.Tasks = append(out.Tasks, step)
	}
	if member {
		x, err := a.iss.Issues.PlanPauseOf(ctx, cp, n)
		if err != nil {
			a.failIssue(w, err)
			return
		}
		if x != nil {
			view := planPauseView(*x)
			out.Paused = &view
		}
	}
	ok(w, out)
}

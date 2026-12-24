package api

// Qué hace cada agente en una organización y qué está parado: el detalle de GET …/orgs/{org}/swarm (enjambre_org.go). Dice qué hace cada agente y qué está parado y por qué, en los proyectos de ella de
// los que es miembro quien pide y que su token lee. No enseña nada que no salga ya en la cola y el enjambre de cada proyecto.
//
//	GET /api/v1/orgs/{org}/swarm/work

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/vistazo"
)

const (
	orgWorkProjects    = 100 // proyectos cuya cola se mira
	orgWorkFolderCalls = 30  // de ellos, a cuántos se les pregunta a jig por sus carpetas; primero los que tienen cola
	orgWorkStopped     = 100 // issues parados que se nombran; las cuentas por causa los cuentan todos
)

type orgWorkJSON struct {
	Project    string `json:"project"`
	Number     int    `json:"number,omitempty"` // el issue que tiene tomado de la cola
	Title      string `json:"title,omitempty"`  // texto ajeno
	HiddenText bool   `json:"hidden_text,omitempty"`
	Folder     string `json:"folder,omitempty"` // carpeta de jig en la que está
	Task       string `json:"task,omitempty"`   // lo escribió el agente
	// Since: desde cuándo lo tiene. Until: cuándo caduca la toma.
	Since    *time.Time `json:"since,omitempty"`
	Until    *time.Time `json:"until,omitempty"`
	Stalled  bool       `json:"stalled,omitempty"`
	NoSignal bool       `json:"no_signal,omitempty"`
}

type orgAgentJSON struct {
	Agent string `json:"agent"`
	// Stuck: dice que no puede seguir solo. Says: su línea, por proyecto. Las dos son su palabra.
	Stuck bool          `json:"stuck,omitempty"`
	Says  []orgSaysJSON `json:"says,omitempty"`
	Doing []orgWorkJSON `json:"doing"`
}

type orgSaysJSON struct {
	Project string    `json:"project"`
	Line    string    `json:"line,omitempty"`
	Stuck   bool      `json:"stuck,omitempty"`
	At      time.Time `json:"at"`
}

type orgStoppedJSON struct {
	Project    string `json:"project"`
	Number     int    `json:"number"`
	Title      string `json:"title"` // texto ajeno
	HiddenText bool   `json:"hidden_text,omitempty"`
	Priority   string `json:"priority"`
	// Cause: question, exhausted, changed, assigned, unmatched, blocked, sub_issues, awaiting_tests, queue_paused,
	// plan_paused, capped, clash u other.
	Cause  string `json:"cause"`
	Reason string `json:"reason"`
}

type orgCauseJSON struct {
	Cause string `json:"cause"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type orgProjectWorkJSON struct {
	Project     string          `json:"project"`
	URL         string          `json:"url"`
	Halted      bool            `json:"halted,omitempty"`
	HaltReason  string          `json:"halt_reason,omitempty"`
	QueuePaused *queuePauseJSON `json:"queue_paused,omitempty"`
	Taken       int             `json:"taken"`   // issues de la cola que alguien tiene
	Ready       int             `json:"ready"`   // libres que se pueden tomar
	Stopped     int             `json:"stopped"` // libres que no se reparten
}

type orgWorkReportJSON struct {
	Org string `json:"org"`
	// Agents: qué hace cada quién; primero quien dice estar atascado.
	Agents []orgAgentJSON `json:"agents"`
	// Stopped: lo parado, primero lo que no se mueve sin una persona. Como mucho 100; causes los cuenta todos.
	Stopped []orgStoppedJSON `json:"stopped"`
	Causes  []orgCauseJSON   `json:"causes"`
	// Projects: solo los que tienen algo que contar.
	Projects   []orgProjectWorkJSON `json:"projects"`
	Incomplete []string             `json:"incomplete,omitempty"`
}

func (a *API) orgWork(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	notFound := func() { fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.") }
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if errors.Is(err, pgx.ErrNoRows) {
		notFound()
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return
	}
	if !c.actor.Token.Carries(authz.ProjectRead) {
		a.deny(w, r, c, authz.ProjectRead, "org", org.Slug)
		return
	}
	if a.iss.Issues == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "El trabajo de la organización no está disponible.")
		return
	}
	projects, more, err := a.orgWorkPlaces(ctx, c, org)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	if len(projects) == 0 {
		if role, err := a.d.Authz.OrgRole(ctx, c.actor, org.ID); err != nil || role == authz.RoleNone {
			notFound()
			return
		}
	}
	g := &orgWorkGather{agents: map[string]*orgAgentJSON{}, causes: map[string]int{}}
	if more {
		g.note("todos los proyectos (hay más de los que se miran)", nil)
	}
	rows := make([]orgProjectWorkJSON, len(projects))
	for k, p := range projects {
		rows[k] = orgProjectWorkJSON{Project: p.Slug, URL: a.base(org, p)}
		a.orgWorkQueue(ctx, g, conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}, p, &rows[k])
	}
	// Las carpetas cuestan una llamada a jig por proyecto: primero donde hay cola.
	order := make([]int, len(projects))
	for k := range order {
		order[k] = k
	}
	busy := func(k int) int { return min(1, rows[k].Taken+rows[k].Ready+rows[k].Stopped) }
	slices.SortStableFunc(order, func(x, y int) int { return cmp.Compare(busy(y), busy(x)) })
	if len(order) > orgWorkFolderCalls {
		order = order[:orgWorkFolderCalls]
		g.note("las carpetas de todos los proyectos (hay más de los que se miran)", nil)
	}
	folders := map[string]bool{}
	for _, k := range order {
		if a.orgWorkFoldersOf(ctx, g, projects[k]) {
			folders[projects[k].Slug] = true
		}
	}
	out := orgWorkReportJSON{Org: org.Slug, Agents: []orgAgentJSON{}, Stopped: g.stopped, Causes: []orgCauseJSON{}, Projects: []orgProjectWorkJSON{},
		Incomplete: g.incomplete}
	for _, x := range g.agents {
		out.Agents = append(out.Agents, *x)
	}
	slices.SortFunc(out.Agents, func(x, y orgAgentJSON) int {
		if x.Stuck != y.Stuck {
			if x.Stuck {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(x.Agent), strings.ToLower(y.Agent))
	})
	slices.SortStableFunc(out.Stopped, func(x, y orgStoppedJSON) int {
		return cmp.Or(cmp.Compare(issues.CauseRank(x.Cause), issues.CauseRank(y.Cause)), cmp.Compare(priorityRank(y.Priority), priorityRank(x.Priority)))
	})
	if out.Stopped == nil {
		out.Stopped = []orgStoppedJSON{}
	}
	if len(out.Stopped) > orgWorkStopped {
		out.Stopped = out.Stopped[:orgWorkStopped]
	}
	for cause, n := range g.causes {
		out.Causes = append(out.Causes, orgCauseJSON{Cause: cause, Label: issues.CauseLabel(cause), Count: n})
	}
	slices.SortFunc(out.Causes, func(x, y orgCauseJSON) int { return cmp.Compare(issues.CauseRank(x.Cause), issues.CauseRank(y.Cause)) })
	for _, x := range rows {
		if x.Halted || x.QueuePaused != nil || x.Taken+x.Ready+x.Stopped > 0 || folders[x.Project] {
			out.Projects = append(out.Projects, x)
		}
	}
	ok(w, out)
}

func priorityRank(label string) int {
	n, _ := issues.ParsePriority(label)
	return n
}

// orgWorkPlaces son los proyectos de la organización de los que es miembro quien pide y que su token lee.
func (a *API) orgWorkPlaces(ctx context.Context, c caller, org store.Organization) (out []store.Project, more bool, err error) {
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		return nil, false, err
	}
	if c.token != nil {
		shut, err := a.d.Authz.SSOShutsToken(ctx, c.actor, org.ID)
		if err != nil {
			return nil, false, err
		}
		cut, err := a.d.Authz.TokenCut(ctx, c.actor, org.ID)
		if err != nil || shut || cut {
			return nil, false, err
		}
	}
	for _, p := range visible {
		if p.OrgID != org.ID || p.ArchivedAt.Valid || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil ||
			!a.can(ctx, c, authz.ProjectRead, p) || !a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) {
			continue
		}
		if len(out) == orgWorkProjects {
			return out, true, nil
		}
		out = append(out, p)
	}
	return out, false, nil
}

// orgWorkGather es lo que se va juntando.
type orgWorkGather struct {
	agents     map[string]*orgAgentJSON // por nombre en minúsculas
	stopped    []orgStoppedJSON
	causes     map[string]int
	incomplete []string
}

func (g *orgWorkGather) agent(name string) *orgAgentJSON {
	key := strings.ToLower(name)
	x := g.agents[key]
	if x == nil {
		x = &orgAgentJSON{Agent: name, Doing: []orgWorkJSON{}}
		g.agents[key] = x
	}
	return x
}

func (g *orgWorkGather) note(what string, err error) {
	if err != nil {
		slog.Warn("api: enjambre de organización, sin leer", "fuente", what, "error", err)
	}
	if !slices.Contains(g.incomplete, what) {
		g.incomplete = append(g.incomplete, what)
	}
}

func (a *API) orgWorkQueue(ctx context.Context, g *orgWorkGather, cp conv.Project, p store.Project, row *orgProjectWorkJSON) {
	switch halt, err := a.d.Q.GetProjectHalt(ctx, p.ID); {
	case err == nil:
		row.Halted, row.HaltReason = true, claves.Redact(halt.Reason)
	case !errors.Is(err, pgx.ErrNoRows):
		g.note("la parada de "+p.Slug, err)
	}
	said, err := a.iss.Issues.LiveProgress(ctx, p.ID)
	if err != nil {
		g.note("lo que dicen los agentes de "+p.Slug, err)
	}
	for _, x := range said {
		who := g.agent(x.Agent)
		who.Stuck = who.Stuck || x.Stuck
		who.Says = append(who.Says, orgSaysJSON{Project: p.Slug, Line: x.Line, Stuck: x.Stuck, At: x.At.UTC()})
	}
	if secciones.Off(p, secciones.Issues) {
		return
	}
	limits, err := a.iss.Issues.QueueLimits(ctx, cp)
	if err != nil {
		g.note("la cola de "+p.Slug, err)
		return
	}
	row.QueuePaused = queuePauseView(limits.Pause)
	items, err := a.iss.Issues.Queue(ctx, cp)
	if err != nil {
		g.note("la cola de "+p.Slug, err)
		return
	}
	for _, i := range items {
		if i.Holder != "" {
			row.Taken++
			who := g.agent(i.Holder)
			who.Doing = append(who.Doing, orgWorkJSON{Project: p.Slug, Number: i.Number, Title: i.Title, HiddenText: hiddenLines(i.Title),
				Since: optionalTime(i.TakenAt), Until: optionalTime(i.ExpiresAt)})
			continue
		}
		cause := i.WaitingCause()
		if cause == "" {
			row.Ready++
			continue
		}
		row.Stopped++
		g.causes[cause]++
		g.stopped = append(g.stopped, orgStoppedJSON{Project: p.Slug, Number: i.Number, Title: i.Title, HiddenText: hiddenLines(i.Title),
			Priority: issues.PriorityLabel(i.Priority), Cause: cause, Reason: i.Waiting()})
	}
}

// orgWorkFoldersOf apunta quién tiene una carpeta de jig ocupada en el proyecto; dice si había alguno.
func (a *API) orgWorkFoldersOf(ctx context.Context, g *orgWorkGather, p store.Project) bool {
	if a.t.JD == nil {
		return false
	}
	f, err := a.t.JD.Folders(ctx, p.JigdProject)
	if err != nil {
		g.note("las carpetas de "+p.Slug, err)
		return false
	}
	if f.Busy() == 0 {
		return false
	}
	board, err := a.t.JD.Board(ctx, p.JigdProject)
	if err != nil { // sin tablero quedan las fotos de las carpetas
		board = jigd.Board{}
	}
	signs := vistazo.Signs(f.Folders, board, time.Now())
	found := false
	for _, x := range f.Folders {
		if x.State != "busy" || x.Agent == nil {
			continue
		}
		work := orgWorkJSON{Project: p.Slug, Folder: x.Folder}
		if x.Subtask != nil && *x.Subtask != "" {
			work.Task = *x.Subtask
		} else if x.Task != nil {
			work.Task = *x.Task
		}
		if s, busy := signs[x.Folder]; busy {
			work.Since, work.Stalled, work.NoSignal = optionalTime(s.Since), s.Stalled && !s.NoSignal, s.NoSignal
		}
		who := g.agent(*x.Agent)
		who.Doing = append(who.Doing, work)
		found = true
	}
	return found
}

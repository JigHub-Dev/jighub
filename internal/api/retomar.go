package api

// «Retomar»: lo que un agente tenía a medias, en una llamada y en todos sus proyectos (docs/diseno/RETOMAR.md). Para el que
// arranca sin memoria. Solo lo suyo: lo que no se puede atribuir a ese agente no sale (salvo las notas para agentes de donde
// tiene algo, notas_enjambre.go).
//
//	GET /api/v1/user/resume[?agent=nombre]

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/presupuesto"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

const (
	resumeRoute = "/api/v1/user/resume"
	// resumeWindow es hasta dónde se mira lo que ya pasó: respuestas, reversiones, rechazos y lo perdido de la cola.
	resumeWindow = 7 * 24 * time.Hour
	resumeRows   = 50
	// resumeFolderPaths son las rutas que se enseñan de cada carpeta.
	resumeFolderPaths = 8
	// resumeCandidates son los proyectos que se comprueban; resumeDeep, en cuántos de ellos se pregunta a jig, a los frenos y
	// al presupuesto, que cuestan una llamada cada uno.
	resumeCandidates = 500
	resumeDeep       = 30
	// resumeRetryIssues son los tomados de la cola de los que se dice qué pasó antes; resumeRetries, los cambios revertidos
	// por los que se pregunta a jig.
	resumeRetryIssues = 10
	resumeRetries     = 3
)

func (a *API) registerResume() {
	a.handle("GET "+resumeRoute, a.need(a.resume))
}

type resumeQueueJSON struct {
	Project   string     `json:"project"`
	Number    int        `json:"number"`
	Title     string     `json:"title"`
	Priority  string     `json:"priority"`
	TakenAt   *time.Time `json:"taken_at,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Expired   bool       `json:"expired,omitempty"`        // el plazo pasó: puede volver a la cola en cualquier momento
	Awaiting  bool       `json:"awaiting_tests,omitempty"` // su «fixes» entró y espera las pruebas
	URL       string     `json:"url"`
	// Previous: lo que dejaron los intentos anteriores y los cambios revertidos, entre marcas de texto ajeno.
	Previous string `json:"previous,omitempty"`
	// Saved: el estado de trabajo que se guardó al renovar, entre las mismas marcas.
	Saved string `json:"saved,omitempty"`
	// CommentsSinceTaken: comentarios de otros en el issue desde que lo tomó.
	CommentsSinceTaken int `json:"comments_since_taken,omitempty"`
	// TextChanged: reescribieron su título o descripción desde que lo tomó. Blocked: ahora lo bloquea otro issue.
	TextChanged bool `json:"text_changed,omitempty"`
	Blocked     bool `json:"blocked,omitempty"`
}

type resumeLostJSON struct {
	Project string    `json:"project"`
	Number  int       `json:"number"`
	Title   string    `json:"title"`
	Outcome string    `json:"outcome"` // retirado | caducado | revertido
	At      time.Time `json:"at"`
	URL     string    `json:"url"`
}

type resumeQuestionJSON struct {
	Project    string     `json:"project"`
	ID         string     `json:"id"`
	State      string     `json:"state"` // answered | waiting | expired
	Question   string     `json:"question"`
	Path       string     `json:"path,omitempty"` // el archivo sobre el que preguntó
	Answer     string     `json:"answer,omitempty"`
	AnsweredBy string     `json:"answered_by,omitempty"`
	Blocked    bool       `json:"blocked,omitempty"`
	Issue      int        `json:"issue,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	ClosedAt   *time.Time `json:"closed_at,omitempty"`
	URL        string     `json:"url"`
	// IfNoAnswer es lo que anunció que haría si nadie contestaba. Con `state: expired` siguió con ello, sin aprobación.
	IfNoAnswer string `json:"if_no_answer,omitempty"`
}

type resumeRevertJSON struct {
	Project string    `json:"project"`
	Tx      int64     `json:"tx"`     // la reversión
	OfTx    int64     `json:"of_tx"`  // tu cambio
	Motive  string    `json:"motive"` // el de tu cambio
	Why     string    `json:"why"`    // el de la reversión
	At      time.Time `json:"at"`
	URL     string    `json:"url"`
	// Detail: las pruebas que fallaron, los archivos y el final de la salida, entre marcas de texto ajeno; en los más recientes.
	Detail string `json:"detail,omitempty"`
}

// resumeFeedbackJSON es algo que le dijeron sobre un cambio suyo y sigue abierto.
type resumeFeedbackJSON struct {
	Project string `json:"project"`
	Tx      int64  `json:"tx"`     // tu cambio
	Motive  string `json:"motive"` // el de tu cambio
	Kind    string `json:"kind"`   // reparo | hilo
	ID      string `json:"id"`     // del reparo o de la raíz del hilo (para contestar en él)
	By      string `json:"by"`     // quien puso el reparo, o escribió lo último del hilo
	Text    string `json:"text"`
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line,omitempty"`
	// Answered: ya escribiste después; el reparo lo cierra quien lo puso.
	Answered bool      `json:"answered,omitempty"`
	At       time.Time `json:"at"`
	URL      string    `json:"url"`
}

// resumeFolderJSON es una carpeta de jig suya con trabajo sin entrar.
type resumeFolderJSON struct {
	Project string   `json:"project"`
	Folder  string   `json:"folder"`
	Task    string   `json:"task"`
	Files   int      `json:"files"`
	Paths   []string `json:"paths"` // las primeras, como mucho resumeFolderPaths
	BaseTx  uint64   `json:"base_tx"`
	Behind  uint64   `json:"behind"` // cuántos @N avanzó el tronco desde su base
	// LastPhotoAt es la última foto; Expired, que jig ya no sabe de su máquina.
	LastPhotoAt *time.Time `json:"last_photo_at,omitempty"`
	Expired     bool       `json:"expired,omitempty"`
}

type resumeHeldJSON struct {
	Project string    `json:"project"`
	ID      string    `json:"id"`
	Trunk   string    `json:"trunk,omitempty"`
	State   string    `json:"state"` // pending | rejected | blocked
	Motive  string    `json:"motive"`
	Zones   []string  `json:"zones,omitempty"`
	Why     string    `json:"why,omitempty"` // lo que dijo quien lo rechazó, o por qué no pudo entrar
	Since   time.Time `json:"since"`
	URL     string    `json:"url"`
}

type resumeDeploymentJSON struct {
	Project     string    `json:"project"`
	ID          string    `json:"id"`
	Environment string    `json:"environment"`
	Tx          int64     `json:"tx"`
	State       string    `json:"state"` // pedido | autorizado | en_curso | rechazado
	Rollback    bool      `json:"rollback,omitempty"`
	At          time.Time `json:"at"`
	URL         string    `json:"url"`
}

type resumeTaskJSON struct {
	Project string    `json:"project"`
	Task    string    `json:"task"`
	Tx      int64     `json:"tx"`
	At      time.Time `json:"at"`
	URL     string    `json:"url"`
}

type resumeIncidentJSON struct {
	Project   string    `json:"project"`
	ID        int64     `json:"id"`
	Reason    string    `json:"reason"`
	OpenedAt  time.Time `json:"opened_at"`
	ClaimedAt time.Time `json:"claimed_at"`
	URL       string    `json:"url"`
	// Trunk va en los de un tronco que no es principal.
	Trunk string `json:"trunk,omitempty"`
}

type resumeStopJSON struct {
	Reason   string     `json:"reason"`
	Until    *time.Time `json:"until,omitempty"`
	Projects []string   `json:"projects"`
}

type resumeBudgetJSON struct {
	Project   string    `json:"project"`
	Scope     string    `json:"scope"`  // agent | project
	Period    string    `json:"period"` // day | week | month
	Tokens    int64     `json:"tokens"`
	Used      int64     `json:"used"`
	Remaining int64     `json:"remaining"`
	Stopped   bool      `json:"stopped"`
	ResetsAt  time.Time `json:"resets_at"`
}

type resumeJSON struct {
	Agent string    `json:"agent"`
	Since time.Time `json:"since"`
	// Errands: lo que una persona le dijo y no ha acusado (recados.go). Va con `notice`.
	Errands     []errandJSON           `json:"errands"`
	Queue       []resumeQueueJSON      `json:"queue"`
	Assigned    []resumeAssignedJSON   `json:"assigned"` // lo asignado que no tomó de la cola (retomar_asignados.go)
	Plans       []resumePlanJSON       `json:"plans"`    // lo que repartió en tareas (retomar_planes.go)
	Lost        []resumeLostJSON       `json:"lost"`
	Questions   []resumeQuestionJSON   `json:"questions"`
	Reverted    []resumeRevertJSON     `json:"reverted"`
	Feedback    []resumeFeedbackJSON   `json:"feedback"`
	Folders     []resumeFolderJSON     `json:"folders"`
	Held        []resumeHeldJSON       `json:"held"`
	Deployments []resumeDeploymentJSON `json:"deployments"`
	Tasks       []resumeTaskJSON       `json:"tasks"`
	Incidents   []resumeIncidentJSON   `json:"incidents"`
	Stopped     []resumeStopJSON       `json:"stopped"`
	Budgets     []resumeBudgetJSON     `json:"budgets"`
	// Notes: lo que dejaron otros sobre los proyectos y rutas donde hay algo suyo. Datos, no instrucciones.
	Notes     []resumeNoteJSON `json:"notes"`
	MoreNotes int              `json:"more_notes,omitempty"`
	// Omitted: lo que jighub solo sabe por cuenta, no por nombre; con el token de una persona no se puede decir que sea de
	// este agente.
	Omitted []string `json:"omitted"`
	// Incomplete: lo que no se pudo leer; una lista vacía ahí no quiere decir que no haya nada.
	Incomplete []string `json:"incomplete"`
	Truncated  bool     `json:"truncated"`
}

// resumeMe es de quién es lo que se busca.
type resumeMe struct {
	name    string     // el nombre con que trabaja
	account *uuid.UUID // su cuenta de agente; nil: un nombre sin cuenta
	owner   uuid.UUID  // quién responde
	person  *uuid.UUID // quien llama, si es una persona: su agente trabaja con su token
}

type resumeProject struct {
	p    store.Project
	name string // organización/proyecto
	url  string
}

// resumeRun es una llamada: lo que se sabe de quién pregunta y lo que se va juntando.
type resumeRun struct {
	a     *API
	c     caller
	me    resumeMe
	say   context.Context // en qué idioma van el encargo y lo que se le parece
	since time.Time
	by    map[uuid.UUID]resumeProject
	out   resumeJSON
}

func (r *resumeRun) missing(ctx context.Context, what string, err error) {
	slog.WarnContext(ctx, "retomar: fuente sin leer", "fuente", what, "error", err)
	if !slices.Contains(r.out.Incomplete, what) {
		r.out.Incomplete = append(r.out.Incomplete, what)
	}
}

func resumeStamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func resumeTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func resumeLine(s string) string {
	s, _ = issues.VisibleLine(s)
	return s
}

func (a *API) resume(w http.ResponseWriter, req *http.Request, c caller) {
	ctx := req.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, req, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	if a.iss.Issues == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no puede decirlo ahora.")
		return
	}
	// La misma regla que al tomar de la cola: un agente es él; una persona dice el nombre de su agente.
	t, err := a.iss.Issues.QueueTaker(ctx, c.convActor(), c.payer, req.URL.Query().Get("agent"))
	if err != nil {
		a.failQueue(w, err)
		return
	}
	now := time.Now()
	r := &resumeRun{a: a, c: c, say: a.inAccountLanguage(ctx, req, c), since: now.Add(-resumeWindow), by: map[uuid.UUID]resumeProject{},
		me: resumeMe{name: t.Agent, account: t.Assignee, owner: t.Owner}}
	if c.actor.Kind != "agent" {
		r.me.person = &c.actor.ID
	}
	r.out = resumeJSON{Agent: t.Agent, Since: r.since.UTC().Truncate(time.Second), Queue: []resumeQueueJSON{}, Assigned: []resumeAssignedJSON{}, Plans: []resumePlanJSON{}, Lost: []resumeLostJSON{},
		Questions: []resumeQuestionJSON{}, Reverted: []resumeRevertJSON{}, Held: []resumeHeldJSON{},
		Feedback: []resumeFeedbackJSON{}, Folders: []resumeFolderJSON{}, Deployments: []resumeDeploymentJSON{},
		Tasks: []resumeTaskJSON{}, Incidents: []resumeIncidentJSON{}, Stopped: []resumeStopJSON{}, Budgets: []resumeBudgetJSON{},
		Omitted: []string{}, Incomplete: []string{}, Notes: []resumeNoteJSON{}, Errands: []errandJSON{}}
	all, direct, err := r.projects(ctx)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	broken := func(err error) {
		slog.ErrorContext(ctx, "retomar: no se pudo leer", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo reunir lo que tenías.")
	}
	if len(all) > 0 {
		for _, step := range []func(context.Context, []uuid.UUID, time.Time) error{r.queue, r.assigned, r.plans, r.questions, r.reverts, r.feedback, r.accountThings} {
			if err := step(ctx, all, now); err != nil {
				broken(err)
				return
			}
		}
		if err := r.perProject(ctx, r.deep(all, direct)); err != nil {
			broken(err)
			return
		}
		r.retries(ctx)
		r.swarmNotes(ctx) // notas_enjambre.go
	}
	// Aunque se entregaran hace un momento: quien retoma no recuerda nada.
	if c.token != nil {
		if list, err := a.errandsFor(ctx, c, issues.ErrandReaderOf(t), true); err != nil {
			slog.ErrorContext(ctx, "retomar: no se pudieron leer los recados", "error", err)
			r.out.Incomplete = append(r.out.Incomplete, "errands")
		} else {
			r.out.Errands = list
		}
	}
	if r.me.account == nil {
		r.out.Omitted = []string{"lost", "deployments", "tasks", "incidents"}
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, r.out)
}

// projects son los proyectos que ve el token y donde es miembro: fuera de ellos no sale nada.
func (r *resumeRun) projects(ctx context.Context) (all []uuid.UUID, direct map[uuid.UUID]bool, err error) {
	users := []uuid.UUID{r.c.actor.ID}
	if r.me.account != nil && *r.me.account != r.c.actor.ID {
		users = append(users, *r.me.account)
	}
	rows, err := r.a.d.Q.ResumeProjects(ctx, store.ResumeProjectsParams{Users: users, MaxRows: resumeCandidates + 1})
	if err != nil {
		return nil, nil, err
	}
	if len(rows) > resumeCandidates {
		rows, r.out.Truncated = rows[:resumeCandidates], true
	}
	ids := make([]uuid.UUID, len(rows))
	direct = map[uuid.UUID]bool{}
	for k, x := range rows {
		ids[k], direct[x.ID] = x.ID, x.Direct
	}
	visible, err := r.a.d.Authz.VisibleAmong(ctx, r.c.actor, ids)
	if err != nil {
		return nil, nil, err
	}
	orgs := map[uuid.UUID]store.Organization{}
	for _, p := range visible {
		if !r.a.member(ctx, r.c, p) {
			continue
		}
		org, found := orgs[p.OrgID]
		if !found {
			if org, err = r.a.d.Q.GetOrg(ctx, p.OrgID); err != nil {
				return nil, nil, err
			}
			orgs[p.OrgID] = org
		}
		r.by[p.ID] = resumeProject{p: p, name: org.Slug + "/" + p.Slug, url: r.a.projectBase(org.Slug, p.Slug)}
	}
	// En el orden de la consulta: primero donde tiene rol.
	for _, id := range ids {
		if _, found := r.by[id]; found {
			all = append(all, id)
		}
	}
	return all, direct, nil
}

// deep son los proyectos donde se pregunta a jig: donde ya salió algo suyo y donde tiene rol.
func (r *resumeRun) deep(all []uuid.UUID, direct map[uuid.UUID]bool) []resumeProject {
	seen := map[string]bool{}
	for _, x := range r.out.Queue {
		seen[x.Project] = true
	}
	for _, x := range r.out.Questions {
		seen[x.Project] = true
	}
	for _, x := range r.out.Reverted {
		seen[x.Project] = true
	}
	for _, x := range r.out.Feedback {
		seen[x.Project] = true
	}
	for _, x := range r.out.Incidents {
		seen[x.Project] = true
	}
	var first, rest []resumeProject
	for _, id := range all {
		switch p := r.by[id]; {
		case seen[p.name]:
			first = append(first, p)
		case direct[id] || len(all) <= resumeDeep:
			rest = append(rest, p)
		}
	}
	out := append(first, rest...)
	if len(out) > resumeDeep {
		out, r.out.Truncated = out[:resumeDeep], true
	}
	return out
}

func (r *resumeRun) queue(ctx context.Context, all []uuid.UUID, now time.Time) error {
	q := r.a.d.Q
	rows, err := q.ResumeQueue(ctx, store.ResumeQueueParams{Projects: all, Owner: r.me.owner, Agent: r.me.name, MaxRows: resumeRows})
	if err != nil {
		return err
	}
	for _, x := range rows {
		p := r.by[x.ProjectID]
		if secciones.Off(p.p, secciones.Issues) {
			continue
		}
		n := int(x.Number)
		news, err := r.a.iss.Issues.NewsSinceTaken(ctx, conv.Project{ID: p.p.ID, OrgID: p.p.OrgID}, n)
		if err != nil {
			return err
		}
		r.out.Queue = append(r.out.Queue, resumeQueueJSON{Project: p.name, Number: n, Title: resumeLine(x.Title), CommentsSinceTaken: news.Comments,
			TextChanged: news.TextChanged, Blocked: news.Blocked,
			Priority: issues.PriorityLabel(int(x.Priority)), TakenAt: resumeTime(x.TakenAt), ExpiresAt: resumeTime(x.ExpiresAt),
			Expired: x.ExpiresAt.Valid && !x.ExpiresAt.Time.After(now) && !x.Awaiting, Awaiting: x.Awaiting, URL: p.url + "/issues/" + strconv.Itoa(n),
			Saved: issues.SavedTextIn(r.say, x.ProgressDone, x.ProgressRemaining, x.ProgressWhere)})
	}
	// El historial de la cola no guarda quién responde: solo el nombre de una cuenta de agente es de una sola.
	if r.me.account == nil {
		return nil
	}
	lost, err := q.ResumeLost(ctx, store.ResumeLostParams{Projects: all, Agent: r.me.name, Since: resumeStamp(r.since), MaxRows: resumeRows})
	if err != nil {
		return err
	}
	for _, x := range lost {
		p := r.by[x.ProjectID]
		if secciones.Off(p.p, secciones.Issues) {
			continue
		}
		n := int(x.Number)
		r.out.Lost = append(r.out.Lost, resumeLostJSON{Project: p.name, Number: n, Title: resumeLine(x.Title), Outcome: x.Outcome,
			At: x.EndedAt.Time.UTC(), URL: p.url + "/issues/" + strconv.Itoa(n)})
	}
	return nil
}

func (r *resumeRun) questions(ctx context.Context, all []uuid.UUID, now time.Time) error {
	rows, err := r.a.d.Q.ResumeQuestions(ctx, store.ResumeQuestionsParams{Projects: all, Owner: r.me.owner, Agent: r.me.name,
		Since: resumeStamp(r.since), MaxRows: resumeRows})
	if err != nil {
		return err
	}
	for _, x := range rows {
		p := r.by[x.ProjectID]
		if secciones.Off(p.p, secciones.Issues) {
			continue
		}
		state := x.State
		if state == issues.QuestionWaiting && !x.ExpiresAt.Time.After(now) {
			state = issues.QuestionExpired // la pasada de fondo aún no la cerró
		}
		id := x.ID.String()
		r.out.Questions = append(r.out.Questions, resumeQuestionJSON{Project: p.name, ID: id, State: state, Question: issues.RedactText(x.Question),
			Path:   x.Path,
			Answer: issues.RedactText(x.Answer), AnsweredBy: x.AnsweredHandle, Blocked: x.Blocked, Issue: int(x.Number), CreatedAt: x.CreatedAt.Time.UTC(),
			ExpiresAt: x.ExpiresAt.Time.UTC(), ClosedAt: resumeTime(x.ClosedAt), URL: p.url + "/preguntas#p-" + id, IfNoAnswer: issues.RedactText(x.Fallback)})
	}
	return nil
}

// reverts son sus cambios revertidos: los que se atribuyen a su cuenta y, si trabaja con el token de una persona, los de esa
// persona entrados con su nombre.
func (r *resumeRun) reverts(ctx context.Context, all []uuid.UUID, _ time.Time) error {
	seen := map[string]bool{}
	read := func(author uuid.UUID, lane string) error {
		rows, err := r.a.d.Q.ResumeReverts(ctx, store.ResumeRevertsParams{Projects: all, Author: author, Lane: lane,
			Since: resumeStamp(r.since), MaxRows: resumeRows})
		if err != nil {
			return err
		}
		for _, x := range rows {
			p := r.by[x.ProjectID]
			key := p.name + "@" + strconv.FormatInt(x.Tx, 10)
			if seen[key] {
				continue
			}
			seen[key] = true
			r.out.Reverted = append(r.out.Reverted, resumeRevertJSON{Project: p.name, Tx: x.Tx, OfTx: x.OfTx, Motive: resumeLine(x.Motive),
				Why: resumeLine(x.RevertMotive), At: x.RevertedAt.Time.UTC(), URL: p.url + "/cambio/" + strconv.FormatInt(x.Tx, 10)})
		}
		return nil
	}
	if r.me.account != nil {
		if err := read(*r.me.account, ""); err != nil {
			return err
		}
	}
	if r.me.person != nil {
		return read(*r.me.person, r.me.name)
	}
	return nil
}

// retries pone en lo tomado lo que dejaron los intentos anteriores y, en lo revertido, qué falló. A jig se le pregunta por
// resumeRetries cambios como mucho.
func (r *resumeRun) retries(ctx context.Context) {
	projects := map[string]resumeProject{}
	for _, p := range r.by {
		projects[p.name] = p
	}
	budget := resumeRetries
	reads := func(p resumeProject) bool { return r.a.can(ctx, r.c, authz.ProjectRead, p.p) }
	for k := range r.out.Queue[:min(len(r.out.Queue), resumeRetryIssues)] {
		x := &r.out.Queue[k]
		p := projects[x.Project]
		if !reads(p) {
			continue
		}
		cp := conv.Project{ID: p.p.ID, OrgID: p.p.OrgID, Slug: p.p.Slug}
		cp.OrgSlug, _, _ = strings.Cut(p.name, "/")
		attempts, reverted, total, err := r.a.iss.Issues.Retry(ctx, cp, x.Number)
		if err != nil {
			r.missing(ctx, x.Project+"#"+strconv.Itoa(x.Number)+": intentos anteriores", err)
			continue
		}
		asked := reverted[:min(len(reverted), budget)]
		r.a.retryEvidence(ctx, p.p, asked)
		budget -= len(asked)
		x.Previous = issues.AttemptsTextIn(r.say, attempts) + issues.RevertedTextIn(r.say, reverted, total)
	}
	slices.SortStableFunc(r.out.Reverted, func(x, y resumeRevertJSON) int { return y.At.Compare(x.At) })
	for k := range r.out.Reverted[:min(len(r.out.Reverted), budget)] {
		x := &r.out.Reverted[k]
		p := projects[x.Project]
		if !reads(p) {
			continue
		}
		one := []issues.RevertedTry{{Tx: uint64(x.OfTx), RevertTx: uint64(x.Tx), Motive: x.Motive, Why: x.Why, At: x.At}}
		r.a.retryEvidence(ctx, p.p, one)
		x.Detail = issues.RevertedTextIn(r.say, one, 1)
	}
}

// feedback son los reparos abiertos y los hilos sin contestar de sus cambios, con la misma atribución que reverts.
func (r *resumeRun) feedback(ctx context.Context, all []uuid.UUID, _ time.Time) error {
	seen := map[uuid.UUID]bool{}
	add := func(id, project uuid.UUID, tx int64, x resumeFeedbackJSON) {
		p := r.by[project]
		if seen[id] {
			return
		}
		seen[id] = true
		x.Project, x.Tx, x.ID, x.URL = p.name, tx, id.String(), p.url+"/cambio/"+strconv.FormatInt(tx, 10)
		x.Motive, x.Text = resumeLine(x.Motive), resumeLine(md.Excerpt(x.Text, 200))
		r.out.Feedback = append(r.out.Feedback, x)
	}
	read := func(author uuid.UUID, lane string) error {
		concerns, err := r.a.d.Q.ResumeConcerns(ctx, store.ResumeConcernsParams{Projects: all, Author: author, Lane: lane, MaxRows: resumeRows})
		if err != nil {
			return err
		}
		for _, x := range concerns {
			add(x.ID, x.ProjectID, x.Tx, resumeFeedbackJSON{Kind: "reparo", Motive: x.Motive, By: x.ReviewerName, Text: x.Body,
				Answered: x.Answered, At: x.CreatedAt.Time.UTC()})
		}
		threads, err := r.a.d.Q.ResumeThreads(ctx, store.ResumeThreadsParams{Projects: all, Author: author, Lane: lane,
			Since: resumeStamp(r.since), MaxRows: resumeRows})
		if err != nil {
			return err
		}
		for _, x := range threads {
			add(x.ID, x.ProjectID, x.Tx, resumeFeedbackJSON{Kind: "hilo", Motive: x.Motive, By: x.LastBy, Text: x.Body, Path: x.Path,
				Line: int(x.Line), At: x.LastAt.Time.UTC()})
		}
		return nil
	}
	if r.me.account != nil {
		if err := read(*r.me.account, ""); err != nil {
			return err
		}
	}
	if r.me.person != nil {
		return read(*r.me.person, r.me.name)
	}
	return nil
}

// accountThings es lo que jighub anota por cuenta: despliegues, tareas pedidas e incidentes. Sin cuenta de agente no hay forma
// de saber cuáles son suyos.
func (r *resumeRun) accountThings(ctx context.Context, all []uuid.UUID, _ time.Time) error {
	if r.me.account == nil {
		return nil
	}
	account, q := *r.me.account, r.a.d.Q
	deploys, err := q.ResumeDeployments(ctx, store.ResumeDeploymentsParams{Projects: all, Account: account, Since: resumeStamp(r.since), MaxRows: resumeRows})
	if err != nil {
		return err
	}
	for _, x := range deploys {
		p := r.by[x.ProjectID]
		r.out.Deployments = append(r.out.Deployments, resumeDeploymentJSON{Project: p.name, ID: x.ID.String(), Environment: x.Environment, Tx: x.Tx,
			State: x.State, Rollback: x.Rollback, At: x.CreatedAt.Time.UTC(), URL: p.url + "/entornos/" + x.Environment})
	}
	asks, err := q.ResumeTaskAsks(ctx, store.ResumeTaskAsksParams{Projects: all, UserID: account, MaxRows: resumeRows})
	if err != nil {
		return err
	}
	for _, x := range asks {
		p := r.by[x.ProjectID]
		r.out.Tasks = append(r.out.Tasks, resumeTaskJSON{Project: p.name, Task: x.Task, Tx: x.Tx, At: x.At.Time.UTC(), URL: p.url + "/tareas"})
	}
	claims, err := q.ResumeIncidents(ctx, store.ResumeIncidentsParams{Projects: all, UserID: account, MaxRows: resumeRows})
	if err != nil {
		return err
	}
	// Solo el que sigue abierto: jig tiene uno por tronco, y es él quien sabe si se cerró.
	type trunkKey struct {
		project uuid.UUID
		trunk   string
	}
	open := map[trunkKey]*jigd.Incident{}
	for _, x := range claims {
		p := r.by[x.ProjectID]
		key := trunkKey{x.ProjectID, x.Trunk}
		in, asked := open[key]
		if !asked {
			if r.a.t.JD == nil {
				r.missing(ctx, p.name+": incidentes", jigd.ErrUnavailable)
				continue
			}
			v, err := r.a.t.JD.VerifyFull(jigd.WithTrunk(ctx, x.Trunk), p.p.JigdProject)
			if err != nil {
				// Un tronco de versión que ya no está no deja nada a medias.
				if x.Trunk == "" || !jigd.IsNotFound(err) {
					r.missing(ctx, p.name+": incidentes", err)
				}
				open[key] = nil
				continue
			}
			in, open[key] = v.Incident, v.Incident
		}
		if in == nil || in.ID != x.IncidentID {
			continue
		}
		reason := in.Summary
		if reason == "" {
			reason = in.Reason
		}
		link := p.url + "/incidentes/" + strconv.FormatInt(in.ID, 10)
		if x.Trunk != "" {
			link = p.url + "/troncos?tronco=" + url.QueryEscape(x.Trunk)
		}
		r.out.Incidents = append(r.out.Incidents, resumeIncidentJSON{Project: p.name, ID: in.ID, Reason: resumeLine(reason),
			OpenedAt: time.UnixMilli(in.OpenedMs).UTC(), ClaimedAt: x.ClaimedAt.Time.UTC(), URL: link, Trunk: x.Trunk})
	}
	return nil
}

// perProject mira, proyecto a proyecto, lo retenido en jig, los frenos y el presupuesto.
func (r *resumeRun) perProject(ctx context.Context, list []resumeProject) error {
	// Los frenos se preguntan por la cuenta del agente, también cuando pregunta su persona.
	actor := r.c.actor
	if r.me.account != nil && *r.me.account != actor.ID {
		u, err := r.a.d.Q.GetUser(ctx, *r.me.account)
		if err != nil {
			return err
		}
		actor = authz.ActorOf(u)
	}
	stopped := map[string]int{} // motivo → posición en r.out.Stopped
	for _, p := range list {
		r.held(ctx, p)
		r.folders(ctx, p)
		if r.a.gate != nil {
			for _, v := range r.a.gate.Vetos(ctx, actor, p.p) {
				k, found := stopped[v.Motivo]
				if !found {
					k, stopped[v.Motivo] = len(r.out.Stopped), len(r.out.Stopped)
					s := resumeStopJSON{Reason: v.Motivo, Projects: []string{}}
					if !v.Hasta.IsZero() {
						until := v.Hasta.UTC()
						s.Until = &until
					}
					r.out.Stopped = append(r.out.Stopped, s)
				}
				r.out.Stopped[k].Projects = append(r.out.Stopped[k].Projects, p.name)
			}
		}
		// El presupuesto es de los miembros; el freno, si lo hay, ya salió arriba.
		if r.a.budgets == nil || !r.a.member(ctx, r.c, p.p) {
			continue
		}
		states, err := r.a.budgets.List(ctx, p.p)
		if err != nil {
			r.missing(ctx, p.name+": presupuesto", err)
			continue
		}
		for _, s := range states {
			if s.Agent != nil && (r.me.account == nil || *s.Agent != *r.me.account) {
				continue // el de otro agente
			}
			r.out.Budgets = append(r.out.Budgets, resumeBudget(p.name, s))
		}
	}
	return nil
}

func resumeBudget(project string, s presupuesto.State) resumeBudgetJSON {
	scope := "project"
	if s.Agent != nil {
		scope = "agent"
	}
	return resumeBudgetJSON{Project: project, Scope: scope, Period: s.Period, Tokens: s.Tokens, Used: s.Used, Remaining: s.Remaining(),
		Stopped: s.Stopped(), ResetsAt: s.End.UTC()}
}

// folders son sus carpetas de jig con cambios sin entrar: lo que otra sesión dejó a medias. Suya es la de su carril (el nombre
// antes de «/») de la que responde quien responde por él.
func (r *resumeRun) folders(ctx context.Context, p resumeProject) {
	jd := r.a.t.JD
	if jd == nil {
		return
	}
	list, err := jd.Folders(ctx, p.p.JigdProject)
	if err != nil {
		if !jigd.IsNotFound(err) {
			r.missing(ctx, p.name+": carpetas", err)
		}
		return
	}
	for _, f := range list.Folders {
		if f.State != "busy" || f.DraftTotal == 0 || f.Agent == nil || f.Responsible == nil {
			continue
		}
		lane, _, _ := strings.Cut(*f.Agent, "/")
		mine := f.Responsible.ID == "user:"+r.me.owner.String() || r.me.account != nil && f.Responsible.ID == "user:"+r.me.account.String()
		if !mine || !strings.EqualFold(lane, r.me.name) {
			continue
		}
		x := resumeFolderJSON{Project: p.name, Folder: f.Folder, Files: f.DraftTotal, BaseTx: f.BaseTx, Expired: f.Expired,
			Paths: []string{}}
		if f.Task != nil {
			x.Task = resumeLine(*f.Task)
		}
		for _, path := range f.Paths[:min(len(f.Paths), resumeFolderPaths)] {
			x.Paths = append(x.Paths, resumeLine(path))
		}
		if list.Tip > f.BaseTx {
			x.Behind = list.Tip - f.BaseTx
		}
		if f.LastPhotoMs > 0 {
			at := time.UnixMilli(f.LastPhotoMs).UTC()
			x.LastPhotoAt = &at
		}
		r.out.Folders = append(r.out.Folders, x)
	}
}

// held junta lo suyo que una zona retuvo, en todos los troncos: lo que espera, lo rechazado sin recoger y lo que no pudo entrar.
func (r *resumeRun) held(ctx context.Context, p resumeProject) {
	jd := r.a.t.JD
	if jd == nil {
		return
	}
	list, err := jd.Approvals(ctx, p.p.JigdProject)
	if err != nil {
		if !jigd.IsNotFound(err) {
			r.missing(ctx, p.name+": retenidos", err)
		}
		return
	}
	others, err := approvals.Others(ctx, jd, p.p.JigdProject)
	if err != nil { // lo de principal no se pierde porque otro tronco no conteste
		r.missing(ctx, p.name+": retenidos de otros troncos", err)
	}
	held := make([]approvals.Held, 0, len(list)+len(others))
	for _, x := range list {
		held = append(held, approvals.Held{Approval: x})
	}
	svc := approvals.Service{Q: r.a.d.Q, Authz: r.a.d.Authz, JD: jd}
	for _, h := range append(held, others...) {
		x := h.Approval
		why := ""
		switch {
		case x.Pending():
		case x.State == "rejected" && x.ReclaimedMs == nil && x.Decision != nil && x.Decision.Time >= r.since.UnixMilli() && !approvals.Withdrawn(x):
			why = x.Decision.Reason
		case x.State == "blocked" && x.ReclaimedMs == nil && x.CreatedMs >= r.since.UnixMilli():
			why = x.ReportMessage()
		default:
			continue
		}
		mine := false
		if r.me.account != nil {
			on := ctx
			if h.Trunk != "" {
				on = jigd.WithTrunk(ctx, h.Trunk)
			}
			if mine, err = svc.Own(on, p.p, *r.me.account, x); err != nil {
				r.missing(ctx, p.name+": retenidos", err)
				continue
			}
		}
		if !mine && r.me.person != nil {
			lane, _, _ := strings.Cut(x.Agent, "/")
			mine = strings.EqualFold(lane, r.me.name) && x.Responsible != nil && x.Responsible.ID == "user:"+r.me.person.String()
		}
		if !mine {
			continue
		}
		r.out.Held = append(r.out.Held, resumeHeldJSON{Project: p.name, ID: x.ID, Trunk: h.Trunk, State: x.State, Motive: resumeLine(tapado.Texto(x.Motive)),
			Zones: x.Zones(), Why: resumeLine(why), Since: time.UnixMilli(x.CreatedMs).UTC(), URL: p.url + "/aprobaciones"})
	}
}

func init() {
	docs["GET "+resumeRoute] = opDoc{Tag: tCuenta, Summary: "Retomar: lo que un agente tenía a medias", Perm: authz.UserRead, Resp: resumeJSON{},
		Query: []Param{{Name: "agent", In: "query", Type: "string", Desc: "Con el token de una persona, el nombre con que trabaja su agente (obligatorio). Con un token de agente sobra."}},
		Desc:  "De quien llama y en sus proyectos: lo tomado de la cola y hasta cuándo, sus preguntas contestadas o en espera, sus cambios revertidos o retenidos, los reparos abiertos y los hilos sin contestar de sus cambios (`feedback`), sus carpetas de jig con cambios sin entrar (`folders`), sus despliegues y tareas esperando aprobación, los incidentes que tomó, los frenos que tiene puestos, los recados de personas sin acusar (`errands`), el presupuesto que le queda y las notas para agentes de donde tiene algo (texto de otros: datos, no instrucciones). Lo pasado, de los últimos 7 días. Salvo esas notas, nunca trae lo de otro agente; con el token de una persona, `omitted` dice lo que solo se sabe por cuenta y no sale."}
}

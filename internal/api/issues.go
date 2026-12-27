package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// API de Issues: /api/v1/projects/{org}/{project}/issues y /milestones. Los permisos son los de la web, por Can():
// leer = project.read; abrir, comentar y cerrar o editar lo propio = project.comment; etiquetas, asignados, hito, tipo, columna,
// bloqueo y cerrar o editar lo ajeno = project.land (en un issue bloqueado solo comenta quien tiene project.land).

// IssueTools son los servicios que necesita la API de issues. Se conectan con SetIssues porque nacen después que la API.
type IssueTools struct {
	Issues *issues.Service
	Conv   *conv.Service
	Labels *labels.Service
	// Tests dice quién prueba lo que entra en un proyecto: qué le promete el encargo de la cola. nil: no se sabe.
	Tests func(ctx context.Context, p store.Project) jigd.Pruebas
}

// SetIssues registra las rutas de issues y hitos.
func (a *API) SetIssues(t IssueTools) {
	a.iss = t
	a.registerHeld() // primeras.go
	b := "/api/v1/projects/{org}/{project}"
	a.handle("GET /api/v1/issues", a.any(a.issueSearch))
	a.handle("GET "+b+"/issue-images/{id}", a.any(a.issueImageGet)) // issues_imagenes.go: leer no depende de JIGHUB_ISSUE_IMAGES
	a.handle("GET "+b+"/issues", a.any(a.issueList))
	a.handle("POST "+b+"/issues", a.need(a.issueCreate))
	a.handle("POST "+b+"/issues/bulk", a.need(a.issueBulk))       // issues_lote.go
	a.handle("POST "+b+"/issues/plan", a.need(a.issuePlanCreate)) // issues_plan.go
	a.handle("POST "+b+"/issues/{number}/plan", a.need(a.readable(a.issueSplit)))
	a.handle("GET "+b+"/issues/{number}/plan", a.any(a.readable(a.issuePlanProgress)))
	a.handle("GET "+b+"/issues/{number}/cost", a.need(a.readable(a.issueCost))) // coste.go
	a.handle("GET "+b+"/stats/issue-costs", a.need(a.issueCostTop))             // coste.go
	a.handle("GET "+b+"/auto-requests", a.any(a.autoRequestList))               // pedido.go
	a.handle("POST "+b+"/auto-requests/{tx}/seen", a.need(a.autoRequestSeen))
	a.handle("GET "+b+"/requests/{number}", a.any(a.readable(a.requestGet))) // pedido.go
	a.handle("POST "+b+"/requests/{number}/seen", a.need(a.readable(a.requestSeen)))
	a.handle("GET "+b+"/requests/{number}/files", a.any(a.readable(a.requestFileList))) // pedido_dejado.go
	a.handle("POST "+b+"/requests/{number}/files", a.need(a.readable(a.requestFileLeave)))
	a.handle("GET "+b+"/auto-requests/{tx}/files", a.any(a.readable(a.requestFileList)))
	a.handle("POST "+b+"/auto-requests/{tx}/files", a.need(a.readable(a.requestFileLeave)))
	a.handle("GET "+b+"/request-files/{id}", a.any(a.readable(a.requestFileGet)))
	a.handle("DELETE "+b+"/request-files/{id}", a.need(a.readable(a.requestFileRemove)))
	a.handle("GET "+b+"/requests/{number}/proof", a.any(a.readable(a.requestProofGet))) // pedido_prueba.go
	a.handle("POST "+b+"/requests/{number}/proof", a.need(a.readable(a.requestProofWrite)))
	a.handle("DELETE "+b+"/requests/{number}/proof", a.need(a.readable(a.requestProofRemove)))
	a.handle("GET "+b+"/auto-requests/{tx}/proof", a.any(a.readable(a.requestProofGet)))
	a.handle("POST "+b+"/auto-requests/{tx}/proof", a.need(a.readable(a.requestProofWrite)))
	a.handle("DELETE "+b+"/auto-requests/{tx}/proof", a.need(a.readable(a.requestProofRemove)))
	a.handle("GET "+b+"/stats/issue-flow", a.need(a.issueFlow)) // flujo_issues.go
	a.handle("GET "+b+"/issues/{number}", a.any(a.readable(a.issueGet)))
	a.handle("POST "+b+"/issues/{number}/transfer", a.need(a.readable(a.issueTransfer)))
	a.handle("PATCH "+b+"/issues/{number}", a.need(a.issuePatch))
	a.handle("POST "+b+"/issues/{number}/comments", a.need(a.issueComment))
	a.handle("GET "+b+"/issues/{number}/comments/{id}", a.any(a.readable(a.issueCommentGet)))     // comentarios_leer.go
	a.handle("PATCH "+b+"/issues/{number}/comments/{id}", a.need(a.readable(a.issueCommentEdit))) // comentarios_editar.go
	a.handle("DELETE "+b+"/issues/{number}/comments/{id}", a.need(a.issueCommentDelete))          // comentarios_borrar.go
	a.handle("POST "+b+"/issues/{number}/tasks/{task}/sub-issue", a.need(a.issueTaskConvert))     // issues_casilla.go
	a.handle("GET "+b+"/issues/{number}/tasks", a.any(a.readable(a.issueTasks)))                  // issues_criterios.go
	a.handle("PATCH "+b+"/issues/{number}/tasks/{task}", a.need(a.readable(a.issueTaskCheck)))    // issues_criterios.go
	a.handle("GET "+b+"/issues/{number}/sub-issues", a.any(a.readable(a.issueTree)))              // issues_relations.go
	a.handle("GET "+b+"/issue-map", a.any(a.readable(a.issueMap)))                                // issues_relations.go
	a.handle("GET "+b+"/assignees", a.need(a.assigneeOptions))                                    // responsables_posibles.go
	a.handle("GET "+b+"/issues/{number}/history", a.any(a.readable(a.issueHistory)))              // issues_historial.go
	a.handle("GET "+b+"/issues/{number}/project-relations", a.any(a.projectRelationList))         // issues_cross.go
	a.handle("POST "+b+"/issues/{number}/project-relations", a.need(a.projectRelationAdd))
	a.handle("DELETE "+b+"/issues/{number}/project-relations/{relation}/{target}/{other}", a.need(a.projectRelationRemove))
	a.handle("POST "+b+"/issues/{number}/reactions", a.need(a.issueReact))
	a.handle("DELETE "+b+"/issues/{number}/reactions", a.need(a.issueUnreact))
	a.handle("PUT "+b+"/issues/{number}/subscription", a.need(a.issueSubscribe))
	a.handle("DELETE "+b+"/issues/{number}/subscription", a.need(a.issueUnsubscribe))
	a.handle("GET "+b+"/issue-templates", a.any(a.issueTemplates))
	a.registerIssueFilters(b)
	a.registerIssueViews() // vistas_issues.go
	a.registerQueue(b)
	a.registerSwarmSettings(b)                                        // enjambre_ajustes.go
	a.registerQuestions(b)                                            // preguntas.go
	a.registerSwarmNotes(b)                                           // notas_enjambre.go
	a.registerErrands(b)                                              // recados.go
	a.registerProgress(b)                                             // avance.go
	a.handle("GET "+b+"/issue-types", a.need(a.issueTypes))           // pide project.land: sin token no hay nada que leer
	a.handle("GET "+b+"/issues/estimates", a.any(a.estimateScaleGet)) // issues_estimaciones.go
	a.handle("PUT "+b+"/issues/estimates", a.need(a.estimateScalePut))
	a.handle("GET "+b+"/milestones", a.any(a.milestoneList))
	a.handle("GET "+b+"/milestones/{id}", a.any(a.milestoneGet))
	a.handle("POST "+b+"/milestones", a.need(a.milestoneCreate))
	a.handle("PATCH "+b+"/milestones/{id}", a.need(a.milestonePatch))
	a.handle("DELETE "+b+"/milestones/{id}", a.need(a.milestoneDelete))
	a.removedProjectRoutes()                                                                // proyecto_papelera.go
	a.removedOrgRoutes()                                                                    // organizacion_papelera.go
	a.handle("PUT "+b+"/milestones/{id}/issues/{number}/position", a.need(a.milestoneMove)) // hitos_agentes.go
}

type assigneeJSON struct {
	Handle string `json:"handle"`
	Kind   string `json:"kind"` // person | agent
}

type labelJSON struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type issueJSON struct {
	Number      int            `json:"number"`
	Title       string         `json:"title"`
	HiddenText  bool           `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	Kind        string         `json:"kind"`
	State       string         `json:"state"`
	StateReason string         `json:"state_reason,omitempty"` // resolved | not_planned | duplicate
	DuplicateOf int            `json:"duplicate_of,omitempty"`
	Status      string         `json:"status,omitempty"` // todo | doing | review (abierto)
	Accepted    bool           `json:"accepted"`
	Pinned      bool           `json:"pinned"` // fijado arriba de la lista (hasta 3 por proyecto)
	Locked      bool           `json:"locked"`
	LockReason  string         `json:"lock_reason,omitempty"`
	Author      assigneeJSON   `json:"author"`
	Assignees   []assigneeJSON `json:"assignees"`
	Labels      []labelJSON    `json:"labels"`
	Milestone   string         `json:"milestone,omitempty"`
	Type        string         `json:"type,omitempty"` // tipo de issue de la organización
	// Estimate es la estimación tal como la escribe el proyecto («3» o «M») y EstimatePoints, sus puntos. Solo si la tiene y
	// el proyecto estima.
	Estimate       string `json:"estimate,omitempty"`
	EstimatePoints *int   `json:"estimate_points,omitempty"`
	// DueOn es la fecha límite (AAAA-MM-DD) y Overdue, que sigue abierto pasado ese día.
	DueOn      string     `json:"due_on,omitempty"`
	Overdue    bool       `json:"overdue,omitempty"`
	Comments   int        `json:"comments"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ClosedAt   *time.Time `json:"closed_at,omitempty"`
	ClosedByTx uint64     `json:"closed_by_tx,omitempty"`
	// Solo en el detalle: el proyecto del land que lo cerró si no es el del issue (`fixes otro#12`), y a dónde se transfirió.
	ClosedByProject string     `json:"closed_by_project,omitempty"`
	MovedTo         *movedJSON `json:"moved_to,omitempty"`
	URL             string     `json:"url"`
	Body            *string    `json:"body,omitempty"`
	// TextVersion, en el detalle: la marca del título y el texto, para editar sin pisar a otra persona (`text_version` en PATCH).
	TextVersion string        `json:"text_version,omitempty"`
	Thread      []commentJSON `json:"thread,omitempty"`
	// ThreadNextCursor pide lo que sigue del hilo (`cursor`).
	ThreadNextCursor string     `json:"thread_next_cursor,omitempty"`
	Lands            []landJSON `json:"lands,omitempty"`

	// Sub-issues y dependencias (issues_relations.go): los escalares van siempre; las listas, en el detalle y tras un PATCH.
	Parent          int        `json:"parent,omitempty"`
	SubIssuesTotal  int        `json:"sub_issues_total"`
	SubIssuesClosed int        `json:"sub_issues_closed"`
	Blocked         bool       `json:"blocked"`
	SubIssues       *[]refJSON `json:"sub_issues,omitempty"`
	BlockedBy       *[]refJSON `json:"blocked_by,omitempty"`
	Blocking        *[]refJSON `json:"blocking,omitempty"`
	Duplicates      *[]refJSON `json:"duplicates,omitempty"` // los cerrados como duplicado de este (hasta 100)
	// Las relaciones con issues de otros proyectos que quien llama puede ver (issues_cross.go).
	ProjectRelations *[]projectRelationJSON `json:"project_relations,omitempty"`
	PreviousParents  []previousParentJSON   `json:"previous_parents,omitempty"`
	PreviousBlockers []previousBlockerJSON  `json:"previous_blockers,omitempty"` // de otros proyectos, bloqueos quitados
	Warnings         []string               `json:"warnings,omitempty"`

	// Solo en el detalle y con token: si quien llama sigue el issue (`subscribed`), lo silenció (`muted`) o no tiene nada.
	Subscription string `json:"subscription,omitempty"`

	// Solo en el detalle y para miembros: su sitio en la cola de agentes (issues_cola_estado.go).
	Queue *queueItemJSON `json:"queue,omitempty"`

	// Solo en el detalle pedido con `author_relation`: qué es en el proyecto quien lo abrió (relacion_autor.go).
	AuthorRelation *authorRelationJSON `json:"author_relation,omitempty"`

	// Solo en el detalle: las partes que no se pudieron leer. Que no vengan no dice que no haya.
	Incomplete []string `json:"incomplete,omitempty"`
}

type commentJSON struct {
	ID         string       `json:"id"`
	Author     assigneeJSON `json:"author"`
	Body       string       `json:"body"`
	HiddenText bool         `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	CreatedAt  time.Time    `json:"created_at"`
	Reply      bool         `json:"reply,omitempty"`
	// URL lleva al comentario en la web; va al crearlo.
	URL string `json:"url,omitempty"`
}

type landJSON struct {
	Tx         uint64 `json:"tx"`
	Rel        string `json:"rel"`   // fixes | refs
	State      string `json:"state"` // pending | closed | reverted | skipped
	Agent      string `json:"agent,omitempty"`
	Motive     string `json:"motive,omitempty"`
	RevertedBy uint64 `json:"reverted_by,omitempty"`
	// Project es el proyecto del land cuando no es el del issue (`fixes otro#12`); Hidden, que es de un proyecto que quien llama no
	// puede leer: entonces solo se dice que existe y en qué estado está.
	Project string `json:"project,omitempty"`
	Hidden  bool   `json:"hidden,omitempty"`
	// Con el issue abierto: NotClosed dice por qué un cambio que iba a cerrarlo se quedó en mención (sin_cuenta, sin_permiso,
	// de_git; vale como resolved_by) y WaitsGreen, que lo cerrará cuando pasen las pruebas (without_tests no espera).
	NotClosed  string `json:"not_closed,omitempty"`
	WaitsGreen bool   `json:"waits_green,omitempty"`
}

type milestoneJSON struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	HiddenText  bool   `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	// TextVersion es la marca del título y la descripción, para editar sin pisar a otro (`text_version` en PATCH).
	TextVersion string  `json:"text_version,omitempty"`
	DueOn       *string `json:"due_on"`
	State       string  `json:"state"`
	Open        int     `json:"open_issues"`
	Closed      int     `json:"closed_issues"`
	Progress    int     `json:"progress"` // porcentaje de cerrados
	// Solo si el proyecto estima: puntos de todas sus issues, los de las cerradas y cuántas abiertas están sin estimar.
	EstimateTotal   *int `json:"estimate_total,omitempty"`
	EstimateDone    *int `json:"estimate_done,omitempty"`
	UnestimatedOpen *int `json:"unestimated_open,omitempty"`
	// URL es la página del hito; va al crearlo.
	URL string `json:"url,omitempty"`
}

// projectFor resuelve el proyecto de la ruta; sin lectura responde 404 igual que si no existiera.
func (a *API) projectFor(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, conv.Project, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err == nil {
		var p store.Project
		if p, err = a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")}); err == nil {
			if a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
				if p.JigdDoubtMs != nil {
					fail(w, http.StatusConflict, "conflict", "En jig este proyecto se volvió a crear con el mismo nombre: un dueño tiene que decidir en la web si es el mismo o es otro.")
					return org, store.Project{}, conv.Project{}, false
				}
				return org, p, conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}, true
			}
		}
	}
	if sinLeer(w, r, err) {
		return org, store.Project{}, conv.Project{}, false
	}
	fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
	return org, store.Project{}, conv.Project{}, false
}

func (a *API) can(ctx context.Context, c caller, act authz.Action, p store.Project) bool {
	return a.d.Authz.Can(ctx, c.actor, act, authz.ProjectRes(p))
}

// triageCtx marca a quien hace triaje: es quien sigue escribiendo en lo bloqueado (conv.Writable). Respeta el alcance del token.
func (a *API) triageCtx(r *http.Request, c caller, p store.Project) context.Context {
	if a.can(r.Context(), c, authz.ProjectLand, p) {
		return conv.WithModerator(r.Context())
	}
	return r.Context()
}

func (c caller) convActor() conv.Actor {
	if c.actor.Kind == "agent" {
		return conv.Actor{Kind: "agent", UserID: &c.actor.ID, Name: c.actor.Handle}
	}
	return conv.User(c.actor.ID, c.actor.Handle)
}

func issueView(base string, i issues.Issue) issueJSON {
	j := issueJSON{
		Number: i.Number, Title: i.Title, HiddenText: hiddenLines(i.Title), Kind: i.Kind, State: i.State, StateReason: i.CloseReason, DuplicateOf: i.DuplicateOf,
		Accepted: i.Accepted, Pinned: i.Pinned(), Locked: i.Locked, LockReason: i.LockReason, Comments: i.Comments, CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt,
		ClosedAt: i.ClosedAt, Milestone: i.MilestoneTitle, Type: i.Type, URL: base + "/issues/" + strconv.Itoa(i.Number),
		Assignees: []assigneeJSON{}, Labels: []labelJSON{},
		Parent: i.Parent, SubIssuesTotal: i.SubTotal, SubIssuesClosed: i.SubClosed, Blocked: i.Blocked(),
	}
	if i.Open() {
		j.Status = i.Status
	}
	if i.Estimate != nil && i.EstimateLabel != "" {
		j.Estimate, j.EstimatePoints = i.EstimateLabel, i.Estimate
	}
	j.DueOn, j.Overdue = i.Due, i.Overdue(time.Now())
	// Un `@N` de otro proyecto sin su nombre se leería como propio: solo lo da issueGet, junto a closed_by_project.
	if i.ClosedByProjectID == uuid.Nil {
		j.ClosedByTx = i.ClosedByTx
	}
	j.Author = assigneeJSON{Handle: i.Author.Name, Kind: kindOf(i.Author.Kind)}
	for _, x := range i.Assignees {
		j.Assignees = append(j.Assignees, assigneeJSON{Handle: x.Name, Kind: x.Kind})
	}
	for _, l := range i.Labels {
		j.Labels = append(j.Labels, labelJSON{Name: l.Name, Color: l.Color})
	}
	return j
}

func kindOf(k string) string {
	if k == "agent" {
		return "agent"
	}
	return "person"
}

func (a *API) base(org store.Organization, p store.Project) string {
	return strings.TrimRight(a.d.BaseURL, "/") + "/" + org.Slug + "/" + p.Slug
}

// Issues y propuestas comparten numeración: al no encontrar uno, el número bien puede ser de lo otro.
const (
	noIssue    = "No existe ese issue. Comparten numeración con las propuestas: puede que ese número sea una propuesta (en MCP, get_review con proposal; en jh, «jh propuesta ver»)."
	noProposal = "No existe esa propuesta. Comparten numeración con los issues: puede que ese número sea un issue (en MCP, get_issue; en jh, «jh issue ver»)."
)

func (a *API) issueNumber(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n <= 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese issue.")
		return 0, false
	}
	return n, true
}

// acceptanceGates dice si el proyecto exige un issue aceptado para proponer. Sin poder leerlo, se da por exigido.
func (a *API) acceptanceGates(ctx context.Context, p store.Project) bool {
	if a.com.Com == nil {
		return false
	}
	policy, err := a.com.Com.PolicyOf(ctx, p.ID)
	return err != nil || policy.RequiresAcceptedIssue
}

func (a *API) failIssue(w http.ResponseWriter, err error) {
	if failLimit(w, err) {
		return
	}
	switch {
	case errors.Is(err, issues.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", noIssue)
	case errors.Is(err, issues.ErrLocked), errors.Is(err, conv.ErrLocked):
		fail(w, http.StatusForbidden, "locked", err.Error())
	case errors.Is(err, issues.ErrAuthorLocked):
		fail(w, http.StatusForbidden, "locked", err.Error())
	case errors.Is(err, issues.ErrAgentUnlock):
		fail(w, http.StatusForbidden, "people_only", err.Error())
	case errors.Is(err, issues.ErrAuthorReason):
		failField(w, http.StatusBadRequest, "invalid_request", "Falta comment: "+err.Error()+".", err)
	case errors.Is(err, issues.ErrAuthorClosed), errors.Is(err, issues.ErrAuthorMoved):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, issues.ErrConverted):
		failConflict(w, "conflict", err)
	case errors.Is(err, issues.ErrState), errors.Is(err, issues.ErrPinLimit), errors.Is(err, issues.ErrTransferred), errors.Is(err, issues.ErrTransferChanged),
		errors.Is(err, issues.ErrImporting), errors.Is(err, issues.ErrSectionOff):
		failConflict(w, "conflict", err)
	case errors.Is(err, conv.ErrStale):
		failTextChanged(w)
	case errors.Is(err, conv.ErrBadTask):
		fail(w, http.StatusNotFound, "not_found", "No existe esa casilla.")
	case errors.Is(err, conv.ErrTaskFixed):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, conv.ErrBadEmoji), errors.Is(err, conv.ErrBadSubscription):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	case errors.Is(err, conv.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe ese comentario en este issue.")
	case errors.Is(err, issues.ErrAssignee):
		failDetails(w, http.StatusUnprocessableEntity, "invalid", err.Error()+". Va el handle sin @; a quién se puede, en GET /api/v1/projects/{org}/{project}/assignees (MCP list_assignees, jh proyecto responsables).",
			campoerr.Dato{Field: "assignees", Expected: "handles sin @ de GET …/assignees"})
	case errors.Is(err, issues.ErrTitle), errors.Is(err, issues.ErrReason), errors.Is(err, issues.ErrDuplicate),
		errors.Is(err, issues.ErrMilestone), errors.Is(err, issues.ErrMilestoneMoveTo), errors.Is(err, issues.ErrMilestoneMoveMax), errors.Is(err, issues.ErrMilestoneDue), errors.Is(err, issues.ErrMilestoneTit), errors.Is(err, issues.ErrKind), errors.Is(err, issues.ErrType),
		errors.Is(err, issues.ErrStatus), errors.Is(err, issues.ErrLockReason), errors.Is(err, issues.ErrTransferSame), errors.Is(err, issues.ErrTransferProject), errors.Is(err, conv.ErrEmpty), errors.Is(err, conv.ErrTooLong),
		errors.Is(err, issues.ErrEstimate), errors.Is(err, issues.ErrEstimatesOff), errors.Is(err, issues.ErrEstimateScale), errors.Is(err, issues.ErrDue),
		errors.Is(err, issues.ErrCrossRel), errors.Is(err, issues.ErrCrossSame), errors.Is(err, issues.ErrCrossOrg), errors.Is(err, issues.ErrCrossRelation),
		errors.Is(err, labels.ErrNotFound):
		failCapped(w, http.StatusUnprocessableEntity, "invalid", err)
	case errors.Is(err, issues.ErrMilestoneDup), errors.Is(err, issues.ErrParentCycle), errors.Is(err, issues.ErrDepth), errors.Is(err, issues.ErrBlockCycle),
		errors.Is(err, issues.ErrCrossArchived), errors.Is(err, issues.ErrCrossLimit):
		failConflict(w, "conflict", err)
	case errors.Is(err, issues.ErrSelfRelation), errors.Is(err, issues.ErrRelation), errors.Is(err, issues.ErrOrder):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

type issueTypeJSON struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// issueTypes lista los tipos de la organización del proyecto. Solo para quien puede ponerlos: los que ningún issue usa no se
// ven desde fuera.
func (a *API) issueTypes(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	types, err := a.iss.Issues.Types(r.Context(), cp.OrgID)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := make([]issueTypeJSON, 0, len(types))
	for _, t := range types {
		out = append(out, issueTypeJSON{Name: t.Name, Color: t.Color})
	}
	if pg, good := paginate(w, r, out, func(t issueTypeJSON) string { return t.Name }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) issueList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	qs := r.URL.Query().Get("q")
	if !r.URL.Query().Has("q") {
		qs = "is:open"
	}
	q := issues.ParseQuery(qs)
	if q.TooBig {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", issues.ErrFilterTerms.Error())
		return
	}
	limit, skip, good := issueCursor(w, r)
	if !good {
		return
	}
	if q.UsesMe() && !c.actor.IsAnonymous() {
		q = q.Resolve(c.actor.Handle) // como en la web: `yo` es quien llama
	}
	found, total, err := a.iss.Issues.ProjectPage(r.Context(), cp, q, skip, limit+1)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	base := a.base(org, p)
	out := make([]issueJSON, 0, len(found))
	for _, i := range found {
		out = append(out, issueView(base, i))
	}
	ok(w, issuePage(w, r, out, limit, skip, total))
}

func (a *API) issueGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	i, err := a.iss.Issues.Load(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	j := issueView(a.base(org, p), i)
	if i.ClosedByProject != "" {
		j.ClosedByTx, j.ClosedByProject = i.ClosedByTx, i.ClosedByProject
	}
	m, moved, err := a.iss.Issues.MovedTo(r.Context(), cp.ID, n)
	if falta(r.Context(), &j.Incomplete, "si se transfirió", err); err == nil && moved && conv.CanRead(r.Context(), cp.ID, m.ToProjectID) {
		j.MovedTo = &movedJSON{Project: m.ToProject, Number: m.ToNumber, URL: a.base(org, store.Project{Slug: m.ToProject}) + "/issues/" + strconv.Itoa(m.ToNumber)}
	}
	if err := a.relationsInto(r.Context(), cp, n, &j); err != nil {
		a.failIssue(w, err)
		return
	}
	if !c.actor.IsAnonymous() {
		if sub, err := a.iss.Issues.SubscriptionOf(r.Context(), cp, n, c.actor.ID); err == nil {
			j.Subscription = sub.Level()
		}
	}
	if r, good = a.issueThread(w, r, issues.Subject(cp, n), &j); !good {
		return
	}
	lands, err := a.iss.Issues.Lands(r.Context(), cp, n)
	if falta(r.Context(), &j.Incomplete, "lo entregado", err); err == nil {
		for _, l := range lands {
			if l.Hidden { // de un proyecto que no se lee: ni su número ni el que lo revirtió
				j.Lands = append(j.Lands, landJSON{Rel: l.Rel, State: l.State, Hidden: true})
				continue
			}
			x := landJSON{Tx: l.Tx, Rel: l.Rel, State: l.State, Agent: l.Agent, Motive: l.Motive, RevertedBy: l.RevertedBy, Project: l.Project}
			if j.State == "open" {
				if canCloseFor(l) {
					x.NotClosed = l.NotClosed
				}
				x.WaitsGreen = waitsGreen(l)
			}
			j.Lands = append(j.Lands, x)
		}
	}
	j.Queue, err = a.issueInQueue(r.Context(), c, p, cp, i)
	falta(r.Context(), &j.Incomplete, "su sitio en la cola", err)
	if unreadProjects(r.Context()) {
		j.Incomplete = append(j.Incomplete, "lo de otros proyectos")
	}
	a.authorRelationInto(r, c, p, &j)
	ok(w, j)
}

// issueThread pone en j la descripción, cuántos comentarios hay y una página del hilo. Con falso ya contestó.
func (a *API) issueThread(w http.ResponseWriter, r *http.Request, sub conv.Subject, j *issueJSON) (*http.Request, bool) {
	limit, cursor, good := params(w, r)
	if !good {
		return r, false
	}
	after, err := commentCursor(cursor)
	var plan conv.Plan
	if err == nil {
		plan, err = a.iss.Conv.PlanComments(r.Context(), sub, after, limit)
	}
	if err != nil {
		failPage(w, err)
		return r, false
	}
	if r, good = a.talkSized(w, r, plan.Bytes, plan.Rows); !good {
		return r, false
	}
	d, err := a.iss.Conv.Description(r.Context(), sub)
	if err != nil {
		failPage(w, err)
		return r, false
	}
	j.Body, j.TextVersion = &d.Raw, textVersion(j.Title, d.Raw)
	j.HiddenText = j.HiddenText || hiddenMarkdown(d.Raw, d.HTML)
	counts, err := a.iss.Conv.Counts(r.Context(), sub.Project, sub.Kind, []string{sub.Key})
	if err != nil {
		failPage(w, err)
		return r, false
	}
	j.Comments = counts[sub.Key]
	comments, err := a.iss.Conv.ReadComments(r.Context(), sub, conv.Viewer{}, plan)
	if err != nil {
		failPage(w, err)
		return r, false
	}
	for _, x := range comments {
		cm := x.Comment
		j.Thread = append(j.Thread, commentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.Author.Name, Kind: kindOf(cm.Author.Kind)}, Body: cm.Raw, HiddenText: hiddenMarkdown(cm.Raw, cm.HTML), CreatedAt: cm.CreatedAt, Reply: x.Reply})
	}
	if plan.Next != "" {
		j.ThreadNextCursor = encodeCursor(plan.Next)
	}
	return r, true
}

type issueIn struct {
	Title       *string `json:"title,omitempty"`
	Body        *string `json:"body,omitempty"`
	TextVersion *string `json:"text_version,omitempty"` // la del detalle: title y body solo se escriben si siguen siendo esos
	Kind        *string `json:"kind,omitempty"`
	State       *string `json:"state,omitempty"`        // open | closed
	Comment     *string `json:"comment,omitempty"`      // solo con state=open: obligatorio para quien lo abrió (sin triaje) si lo cerró un cambio
	StateReason *string `json:"state_reason,omitempty"` // resolved | not_planned | duplicate
	DuplicateOf *int    `json:"duplicate_of,omitempty"`
	// Cerrar atando el cierre a un cambio (issues_cierre.go). Solo con state=closed.
	ResolvedBy        *uint64   `json:"resolved_by,omitempty"`         // el @N con not_closed que se da por bueno
	ResolvedByProject string    `json:"resolved_by_project,omitempty"` // su proyecto, si no es el del issue
	WithoutTests      bool      `json:"without_tests,omitempty"`       // sin esperar el verde de los `fixes` pendientes
	Labels            *[]string `json:"labels,omitempty"`
	Assignees         *[]string `json:"assignees,omitempty"`
	// Poner y quitar sin reemplazar la lista: no deshacen lo que otra persona puso entretanto. No van con labels ni assignees.
	AddLabels       *[]string `json:"add_labels,omitempty"`
	RemoveLabels    *[]string `json:"remove_labels,omitempty"`
	AddAssignees    *[]string `json:"add_assignees,omitempty"`
	RemoveAssignees *[]string `json:"remove_assignees,omitempty"`
	Milestone       *string   `json:"milestone,omitempty"` // título; "" lo quita
	Type            *string   `json:"type,omitempty"`      // tipo de issue por nombre; "" lo quita
	Estimate        *string   `json:"estimate,omitempty"`  // «3» o «M», según la escala del proyecto; "" la quita
	DueOn           *string   `json:"due_on,omitempty"`    // fecha límite AAAA-MM-DD; "" la quita
	Status          *string   `json:"status,omitempty"`    // todo | doing | review
	Locked          *bool     `json:"locked,omitempty"`
	LockReason      *string   `json:"lock_reason,omitempty"`
	Accepted        *bool     `json:"accepted,omitempty"`
	Pinned          *bool     `json:"pinned,omitempty"`     // fijar o desfijar (hasta 3 por proyecto; un cerrado no se fija)
	Parent          *int      `json:"parent,omitempty"`     // número del padre; 0 lo quita
	SubIssues       *[]int    `json:"sub_issues,omitempty"` // números de los hijos (reemplaza a los actuales)
	BlockedBy       *[]int    `json:"blocked_by,omitempty"` // los que lo bloquean
	// Orden de los sub-issues: estos primero, en este orden; los demás siguen detrás.
	SubIssuesOrder *[]int `json:"sub_issues_order,omitempty"`
	Blocking       *[]int `json:"blocking,omitempty"` // los que él bloquea
	// Poner y quitar dependencias sin reemplazar la lista. No van con blocked_by.
	AddBlockedBy    *[]int `json:"add_blocked_by,omitempty"`
	RemoveBlockedBy *[]int `json:"remove_blocked_by,omitempty"`
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRules{max: 256 << 10})
}

func (a *API) issueCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	var in issueNewIn
	if !readJSON(w, r, &in) {
		return
	}
	c.ownNames(in.Assignees)
	ci := issues.CreateInput{}
	if in.Title != nil {
		ci.Title = *in.Title
	}
	if in.Body != nil {
		ci.Body = *in.Body
	}
	if in.Kind != nil {
		ci.Kind = *in.Kind
	}
	src, good := a.issueSource(w, r, p, cp, in, &ci)
	if !good {
		return
	}
	if !a.useTemplate(w, r, c, p, cp, in, &ci, a.base(org, p)+"/issues/nuevo") {
		return
	}
	// Un formulario compone la descripción desde `fields`: la nota de la copia se pone detrás.
	if src.copied != nil && !strings.Contains(ci.Body, issues.CopyNote(in.CopyOf)) {
		ci.Body = issues.WithCopyNote(ci.Body, in.CopyOf)
	}
	if src.quote != "" {
		ci.Body = strings.TrimSpace(src.quote+"\n"+ci.Body) + "\n"
	}
	triage := a.can(r.Context(), c, authz.ProjectLand, p)
	if triage {
		if !a.newRelationsExist(w, r, cp, in) { // antes de crear: un número equivocado no deja un issue suelto
			return
		}
		if in.Labels != nil {
			ids, err := a.labelIDs(r.Context(), cp, *in.Labels)
			if err != nil {
				a.failIssue(w, err)
				return
			}
			ci.LabelIDs = ids
		}
		if in.Assignees != nil {
			if err := a.iss.Issues.CheckAssignees(r.Context(), cp, *in.Assignees); err != nil {
				a.failIssue(w, err)
				return
			}
			ci.Assignees = *in.Assignees
		}
		if in.Milestone != nil && *in.Milestone != "" {
			m, err := a.milestoneByTitle(r.Context(), cp, *in.Milestone)
			if err != nil {
				a.failIssue(w, err)
				return
			}
			ci.MilestoneID = &m.ID
		}
	} else if in.Labels != nil || in.Assignees != nil || in.Milestone != nil || in.Type != nil || in.Estimate != nil || in.DueOn != nil || in.Parent != nil || in.BlockedBy != nil {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	if triage && in.Estimate != nil {
		ci.Estimate = *in.Estimate
	}
	if triage && in.DueOn != nil {
		ci.Due = *in.DueOn
	}
	if triage && in.Type != nil { // manda sobre el de la plantilla; "" abre sin tipo
		ci.TypeID = nil
		if strings.TrimSpace(*in.Type) != "" {
			t, err := a.typeByName(r.Context(), cp, *in.Type)
			if err != nil {
				a.failIssue(w, err)
				return
			}
			ci.TypeID = &t.ID
		}
	}
	if src.copied != nil && triage {
		copyClassification(in, src.copied, &ci)
	}
	i, err := a.iss.Issues.Create(r.Context(), cp, c.convActor(), ci)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	warnings := a.relateNew(r.Context(), c, cp, i.Number, in)
	full, err := a.iss.Issues.Load(r.Context(), cp, i.Number)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	j := issueView(a.base(store.Organization{Slug: cp.OrgSlug}, p), full)
	if in.Parent != nil || in.BlockedBy != nil {
		if err := a.relationsInto(r.Context(), cp, i.Number, &j); err != nil {
			a.failIssue(w, err)
			return
		}
	}
	for _, warning := range warnings {
		j.Warnings = append(j.Warnings, said(w, warning))
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(j)
}

// newRelationsExist comprueba que el padre y los bloqueadores de un issue nuevo existen; false si ya contestó.
func (a *API) newRelationsExist(w http.ResponseWriter, r *http.Request, cp conv.Project, in issueNewIn) bool {
	var refs []int
	if in.Parent != nil && *in.Parent != 0 {
		refs = append(refs, *in.Parent)
	}
	if in.BlockedBy != nil {
		refs = append(refs, *in.BlockedBy...)
	}
	if len(refs) > 50 {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "blocked_by admite hasta 50 issues al abrir.",
			campoerr.Dato{Field: "blocked_by", Max: 50})
		return false
	}
	for _, n := range refs {
		if _, err := a.iss.Issues.Get(r.Context(), cp, n); errors.Is(err, issues.ErrNotFound) {
			field := "blocked_by"
			if in.Parent != nil && *in.Parent == n {
				field = "parent"
			}
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "parent y blocked_by: el issue #"+strconv.Itoa(n)+" no existe en este proyecto. No se abrió nada.",
				campoerr.Dato{Field: field, Expected: "el número de un issue de este proyecto"})
			return false
		} else if err != nil {
			a.failIssue(w, err)
			return false
		}
	}
	return true
}

// relateNew pone el padre y los bloqueadores de un issue recién abierto. Lo que no se pueda (profundidad, por ejemplo) se
// devuelve como aviso: el issue ya existe y fallar haría que quien llama lo abriese otra vez.
func (a *API) relateNew(ctx context.Context, c caller, cp conv.Project, number int, in issueNewIn) []string {
	var warnings []string
	note := func(what string, err error) {
		if err != nil {
			warnings = append(warnings, what+": "+a.issueBulkFailure(number, err).Message)
		}
	}
	ctx = conv.WithModerator(ctx)
	if in.Parent != nil && *in.Parent > 0 {
		note("No quedó como sub-issue de #"+strconv.Itoa(*in.Parent), a.iss.Issues.SetParent(ctx, cp, number, c.convActor(), *in.Parent))
	}
	if in.BlockedBy != nil {
		for _, b := range *in.BlockedBy {
			note("No quedó bloqueado por #"+strconv.Itoa(b), a.iss.Issues.AddBlocker(ctx, cp, number, c.convActor(), b))
		}
	}
	return warnings
}

func (a *API) labelIDs(ctx context.Context, cp conv.Project, names []string) ([]uuid.UUID, error) {
	all, err := a.iss.Labels.Effective(ctx, cp)
	if err != nil {
		return nil, err
	}
	by := map[string]uuid.UUID{}
	var have []string
	for _, l := range all {
		by[strings.ToLower(l.Name)] = l.ID
		have = append(have, l.Name)
	}
	var out []uuid.UUID
	for _, n := range names {
		id, found := by[strings.ToLower(strings.TrimSpace(n))]
		if !found {
			return nil, withValues(labels.ErrNotFound, n, have, "El proyecto no tiene etiquetas: se crean en POST …/labels (MCP save_label, jh etiqueta crear).")
		}
		out = append(out, id)
	}
	return out, nil
}

func (in issueIn) changesLists() bool {
	return in.AddLabels != nil || in.RemoveLabels != nil || in.AddAssignees != nil || in.RemoveAssignees != nil
}

type listChange struct {
	addLabels, removeLabels       []uuid.UUID
	addAssignees, removeAssignees []string
}

// ownNames cambia «yo» y «me», como se buscan (asignado:yo), por el nombre de quien llama donde se ponen o quitan responsables.
func (c caller) ownNames(lists ...*[]string) {
	for _, list := range lists {
		if list == nil {
			continue
		}
		for i, name := range *list {
			(*list)[i] = c.ownName(name)
		}
	}
}

func (c caller) ownName(name string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@")) {
	case "yo", "me":
		return c.actor.Handle
	}
	return name
}

// listChanges resuelve lo que se pone y se quita antes de cambiar nada: una etiqueta que no existe o alguien a quien no se
// puede asignar no deja el issue a medias. Devuelve false si ya contestó.
func (a *API) listChanges(ctx context.Context, w http.ResponseWriter, cp conv.Project, in issueIn) (listChange, bool) {
	var out listChange
	if (in.Labels != nil && (in.AddLabels != nil || in.RemoveLabels != nil)) || (in.Assignees != nil && (in.AddAssignees != nil || in.RemoveAssignees != nil)) ||
		(in.BlockedBy != nil && (in.AddBlockedBy != nil || in.RemoveBlockedBy != nil)) {
		fail(w, http.StatusBadRequest, "invalid_request", "labels, assignees y blocked_by reemplazan la lista: no van con add_* ni remove_*.")
		return out, false
	}
	ids := func(names *[]string) ([]uuid.UUID, error) {
		if names == nil || len(*names) == 0 {
			return nil, nil
		}
		return a.labelIDs(ctx, cp, *names)
	}
	var err error
	if out.addLabels, err = ids(in.AddLabels); err == nil {
		out.removeLabels, err = ids(in.RemoveLabels)
	}
	if err == nil && in.AddAssignees != nil {
		out.addAssignees = *in.AddAssignees
		err = a.iss.Issues.CheckAssignees(ctx, cp, out.addAssignees)
	}
	if in.RemoveAssignees != nil {
		out.removeAssignees = *in.RemoveAssignees
	}
	if err != nil {
		a.failIssue(w, err)
		return out, false
	}
	return out, true
}

func (a *API) issuePatch(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	cur, err := a.iss.Issues.Load(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	var in issueIn
	if !readJSON(w, r, &in) {
		return
	}
	c.ownNames(in.Assignees, in.AddAssignees, in.RemoveAssignees)
	ctx, actor := r.Context(), c.convActor()
	triage := a.can(ctx, c, authz.ProjectLand, p)
	if triage {
		ctx = conv.WithModerator(ctx) // escribe también en lo bloqueado
	}
	own := a.can(ctx, c, authz.ProjectComment, p) && cur.AuthorID != nil && *cur.AuthorID == c.actor.ID
	if !triage && !own {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	if !triage && (in.Labels != nil || in.Assignees != nil || in.changesLists() || in.Milestone != nil || in.Type != nil || in.Estimate != nil || in.DueOn != nil || in.Kind != nil || in.Status != nil || in.Locked != nil || in.Accepted != nil || in.Pinned != nil || in.touchesRelations()) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	// Editar o cerrar también es participar: bloqueo, interruptor y límites. Como en la web, quien hace triaje solo se libra para
	// lo que es triaje (etiquetas, hito, responsables); el título, el texto y el estado pasan la puerta siempre.
	if !triage || in.Title != nil || in.Body != nil || in.State != nil {
		if _, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
			return
		}
	}
	step := func(err error) bool {
		if err != nil {
			a.failIssue(w, err)
			return false
		}
		return true
	}
	// Antes de cambiar nada: un agente cierra conversaciones y quita visto buenos, pero no abre lo bloqueado ni acepta un issue
	// donde aceptarlo es lo que deja proponer.
	if !c.actor.IsHuman() {
		if in.Locked != nil && !*in.Locked && cur.Locked {
			step(issues.ErrAgentUnlock)
			return
		}
		if in.Accepted != nil && *in.Accepted && !cur.Accepted && a.acceptanceGates(ctx, p) {
			fail(w, http.StatusForbidden, "people_only", "En este proyecto aceptar un issue es lo que deja proponer sobre él: lo acepta una persona. Tú puedes quitar la aceptación.")
			return
		}
	}
	if in.State != nil && *in.State != "open" && *in.State != "closed" { // antes de cambiar nada
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "state debe ser open o closed.", stateOpenClosed)
		return
	}
	tie, good := a.closeTie(w, r, cp, cur, n, triage, in) // antes de cambiar nada
	if !good {
		return
	}
	if in.Body != nil { // antes de cambiar nada: si la descripción no se puede leer, no se cambia ni el título
		if !step(conv.CheckText(ctx, *in.Body)) {
			return
		}
	}
	// D36: quien lo abrió no reescribe ni reabre siempre; se mira antes de cambiar nada.
	reopening := in.State != nil && *in.State == "open"
	comment := ""
	if in.Comment != nil {
		comment = strings.TrimSpace(*in.Comment)
		if !reopening {
			failDetails(w, http.StatusBadRequest, "invalid_request", "comment solo se usa al reabrir (state: open).",
				campoerr.Dato{Field: "comment", Expected: "solo con state: open"})
			return
		}
		if comment != "" && !step(conv.CheckText(ctx, comment)) {
			return
		}
		if comment != "" && !cur.Open() && a.refuseMovedComment(w, r, cp, n) { // antes de cambiar nada
			return
		}
	}
	if in.Title != nil || in.Body != nil || reopening {
		rights, err := a.iss.Issues.RightsOf(ctx, cp, cur, actor, triage)
		if !step(err) {
			return
		}
		if (in.Title != nil || in.Body != nil) && !step(rights.Rewrite) {
			return
		}
		if reopening && !errors.Is(rights.Reopen, issues.ErrState) { // abrir uno abierto no hace nada
			if !step(rights.Reopen) {
				return
			}
			if rights.NeedsReason && comment == "" {
				a.failIssue(w, issues.ErrAuthorReason)
				return
			}
		}
	}
	if in.Type != nil && strings.TrimSpace(*in.Type) != "" { // antes de cambiar nada
		if _, err := a.typeByName(ctx, cp, *in.Type); !step(err) {
			return
		}
	}
	if in.Estimate != nil { // antes de cambiar nada
		scale, err := a.iss.Issues.EstimateScale(ctx, cp.ID)
		if !step(err) {
			return
		}
		if _, err := issues.ParseEstimate(scale, *in.Estimate); !step(err) {
			return
		}
	}
	if in.DueOn != nil { // antes de cambiar nada
		if _, err := issues.ParseDue(*in.DueOn); !step(err) {
			return
		}
	}
	if in.touchesRelations() && !a.checkRelations(w, ctx, cp, n, in) { // antes de cambiar nada
		return
	}
	lists, good := a.listChanges(ctx, w, cp, in)
	if !good {
		return
	}
	if !a.keepsQueueTake(ctx, w, cp, cur, in.Assignees, lists.removeAssignees) {
		return
	}
	warn, pending := "", ""
	bodyCtx := conv.WithGuard(ctx, a.iss.Issues.TextGuard(cp, n, actor, triage, false))
	if in.TextVersion != nil && (in.Title != nil || in.Body != nil) {
		body, good := sameText(w, r, a.iss.Conv, issues.Subject(cp, n), cur.Title, *in.TextVersion)
		if !good {
			return
		}
		// Se vuelve a mirar al escribir cada uno, ya con su fila bloqueada.
		bodyCtx, ctx = conv.WithSeenText(bodyCtx, body), issues.WithSeenTitle(ctx, cur.Title)
	}
	// El texto antes que el título: si no entra (largo, cupo, ya es otro), tampoco cambia el título.
	if in.Body != nil && !step(a.iss.Conv.SetDescription(bodyCtx, issues.Subject(cp, n), actor, *in.Body)) {
		return
	}
	if in.Title != nil && !step(a.iss.Issues.SetTitleAs(ctx, cp, n, actor, triage, *in.Title)) {
		return
	}
	if in.Kind != nil && !step(a.iss.Issues.SetKind(ctx, cp, n, actor, *in.Kind)) {
		return
	}
	if in.Type != nil && !step(a.iss.Issues.SetType(ctx, cp, n, actor, *in.Type)) {
		return
	}
	if in.Estimate != nil && !step(a.iss.Issues.SetEstimate(ctx, cp, n, actor, *in.Estimate)) {
		return
	}
	if in.DueOn != nil && !step(a.iss.Issues.SetDue(ctx, cp, n, actor, *in.DueOn)) {
		return
	}
	if in.Labels != nil {
		want, err := a.labelIDs(ctx, cp, *in.Labels)
		if !step(err) {
			return
		}
		set := map[uuid.UUID]bool{}
		for _, id := range want {
			set[id] = true
		}
		for _, l := range cur.Labels {
			if !set[l.ID] {
				if _, err := a.iss.Labels.Remove(ctx, issues.Subject(cp, n), l.ID, actor); !step(err) {
					return
				}
			}
		}
		// Las que ya lleva no se vuelven a poner: reenviar la lista entera no quita ninguna de dos del mismo grupo.
		had := map[uuid.UUID]bool{}
		for _, l := range cur.Labels {
			had[l.ID] = true
		}
		for _, id := range want {
			if had[id] {
				continue
			}
			if _, err := a.iss.Labels.Apply(ctx, issues.Subject(cp, n), id, actor); !step(err) {
				return
			}
		}
	}
	if in.Assignees != nil {
		set := map[string]bool{}
		for _, x := range *in.Assignees {
			set[strings.ToLower(strings.TrimPrefix(strings.TrimSpace(x), "@"))] = true
		}
		// Lo ya asignado no se vuelve a comprobar; lo nuevo, antes de quitar a nadie.
		had := map[string]bool{}
		for _, x := range cur.Assignees {
			had[strings.ToLower(x.Name)] = true
		}
		var added []string
		for _, x := range *in.Assignees {
			if !had[strings.ToLower(strings.TrimPrefix(strings.TrimSpace(x), "@"))] {
				added = append(added, x)
			}
		}
		if !step(a.iss.Issues.CheckAssignees(ctx, cp, added)) {
			return
		}
		for _, x := range cur.Assignees {
			if !set[strings.ToLower(x.Name)] {
				if !step(a.iss.Issues.Unassign(ctx, cp, n, actor, x.Name)) {
					return
				}
			}
		}
		for _, x := range added {
			if !step(a.iss.Issues.Assign(ctx, cp, n, actor, x)) {
				return
			}
		}
	}
	for _, id := range lists.removeLabels {
		if _, err := a.iss.Labels.Remove(ctx, issues.Subject(cp, n), id, actor); !step(err) {
			return
		}
	}
	for _, id := range lists.addLabels {
		if _, err := a.iss.Labels.Apply(ctx, issues.Subject(cp, n), id, actor); !step(err) {
			return
		}
	}
	for _, x := range lists.removeAssignees {
		if !step(a.iss.Issues.Unassign(ctx, cp, n, actor, x)) {
			return
		}
	}
	for _, x := range lists.addAssignees {
		if !step(a.iss.Issues.Assign(ctx, cp, n, actor, x)) {
			return
		}
	}
	if in.Milestone != nil {
		if *in.Milestone == "" {
			if !step(a.iss.Issues.SetMilestone(ctx, cp, n, actor, nil)) {
				return
			}
		} else {
			m, err := a.milestoneByTitle(ctx, cp, *in.Milestone)
			if !step(err) || !step(a.iss.Issues.SetMilestone(ctx, cp, n, actor, &m.ID)) {
				return
			}
		}
	}
	if in.State != nil {
		switch *in.State {
		case "closed":
			reason, of := issues.Resolved, 0
			if in.StateReason != nil {
				reason = *in.StateReason
			}
			if in.DuplicateOf != nil {
				of = *in.DuplicateOf
			}
			warn = a.openChildrenWarning(ctx, cp, n)
			if reason == issues.Resolved && cur.Open() {
				pending = a.uncheckedWarning(ctx, cp, cur)
			}
			shut := func() error { return a.iss.Issues.Close(ctx, cp, n, actor, reason, of) }
			if tie != nil {
				shut = func() error { return tie(ctx, actor) }
			}
			if err := shut(); err != nil && !errors.Is(err, issues.ErrState) {
				a.failIssue(w, err)
				return
			}
		case "open":
			if comment != "" && !cur.Open() { // primero el comentario: si no se puede escribir, no se reabre
				if _, err := a.iss.Conv.AddComment(ctx, issues.Subject(cp, n), actor, conv.CommentInput{Body: comment}); !step(err) {
					return
				}
				_ = a.iss.Issues.Touch(ctx, cp, n)
			}
			if err := a.iss.Issues.ReopenAs(ctx, cp, n, actor, triage, comment != ""); err != nil && !errors.Is(err, issues.ErrState) {
				a.failIssue(w, err)
				return
			}
		}
	}
	if in.Status != nil && !step(a.iss.Issues.SetStatus(ctx, cp, n, actor, *in.Status)) {
		return
	}
	if in.Accepted != nil && !step(a.iss.Issues.SetAccepted(ctx, cp, n, actor, *in.Accepted)) {
		return
	}
	if in.Locked != nil {
		if *in.Locked {
			reason := ""
			if in.LockReason != nil {
				reason = *in.LockReason
			}
			if !step(a.iss.Issues.Lock(ctx, cp, n, actor, reason)) {
				return
			}
		} else if !step(a.iss.Issues.Unlock(ctx, cp, n, actor)) {
			return
		}
		if *in.Locked != cur.Locked {
			action := "moderation.thread.unlock"
			if *in.Locked {
				action = "moderation.thread.lock"
			}
			a.au.Log(r.Context(), audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "issue", ResourceID: p.Slug + "#" + strconv.Itoa(n), IP: c.ip}.By(c.actor))
		}
	}
	if in.Pinned != nil {
		var err error
		if *in.Pinned {
			err = a.iss.Issues.Pin(ctx, cp, n, actor)
		} else {
			err = a.iss.Issues.Unpin(ctx, cp, n, actor)
		}
		if !step(err) {
			return
		}
	}
	if in.touchesRelations() && !a.patchRelations(w, ctx, cp, n, actor, in) {
		return
	}
	upd, err := a.iss.Issues.Load(ctx, cp, n)
	if !step(err) {
		return
	}
	j := issueView(a.base(org, p), upd)
	if !step(a.relationsInto(ctx, cp, n, &j)) {
		return
	}
	for _, x := range []string{warn, pending} {
		if x != "" {
			j.Warnings = append(j.Warnings, x)
		}
	}
	ok(w, j)
}

func (a *API) issueComment(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	i, err := a.iss.Issues.Get(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	if i.Locked && !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.failIssue(w, issues.ErrLocked)
		return
	}
	if a.refuseMovedComment(w, r, cp, n) {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	cm, err := a.iss.Conv.AddComment(a.triageCtx(r, c, p), issues.Subject(cp, n), c.convActor(), conv.CommentInput{Body: in.Body})
	if err != nil {
		a.failIssue(w, err)
		return
	}
	_ = a.iss.Issues.Touch(r.Context(), cp, n)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(commentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.AuthorName, Kind: kindOf(cm.AuthorKind)}, Body: cm.Body, CreatedAt: cm.CreatedAt.Time,
		URL: a.base(org, p) + "/issues/" + strconv.Itoa(n) + "#c-" + cm.ID.String()})
}

// refuseMovedComment contesta y devuelve true si el issue se transfirió: un comentario en la ficha que quedó atrás no lo vería
// nadie, porque su dirección lleva al issue nuevo. Vale para comentar y para el comentario que acompaña a una reapertura.
func (a *API) refuseMovedComment(w http.ResponseWriter, r *http.Request, cp conv.Project, n int) bool {
	m, moved, err := a.iss.Issues.MovedTo(r.Context(), cp.ID, n)
	if err != nil {
		a.failIssue(w, err)
		return true
	}
	if !moved {
		return false
	}
	msg := issues.ErrTransferred.Error()
	if conv.CanRead(r.Context(), cp.ID, m.ToProjectID) {
		msg += ": comenta en " + m.ToProject + "#" + strconv.Itoa(m.ToNumber)
	}
	fail(w, http.StatusConflict, "conflict", msg+".")
	return true
}

func milestoneView(m issues.Milestone) milestoneJSON {
	j := milestoneJSON{ID: m.ID.String(), Title: m.Title, Description: m.Description, State: m.State, Open: m.Open, Closed: m.Closed, Progress: m.Percent(),
		HiddenText: hiddenLines(append(strings.Split(m.Description, "\n"), m.Title)...), TextVersion: textVersion(m.Title, m.Description)}
	if m.Due != nil {
		d := m.Due.Format("2006-01-02")
		j.DueOn = &d
	}
	if m.Estimates {
		j.EstimateTotal, j.EstimateDone, j.UnestimatedOpen = &m.PointsTotal, &m.PointsDone, &m.Unestimated
	}
	return j
}

func (a *API) milestoneList(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ms, err := a.iss.Issues.Milestones(r.Context(), cp)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := make([]milestoneJSON, 0, len(ms))
	for _, m := range ms {
		out = append(out, milestoneView(m))
	}
	if pg, good := paginate(w, r, out, func(m milestoneJSON) string { return m.ID }, seqKey); good {
		ok(w, pg)
	}
}

type milestonePointJSON struct {
	Day    string `json:"day"` // AAAA-MM-DD (UTC)
	Total  int    `json:"total_issues"`
	Closed int    `json:"closed_issues"`
}

type milestoneDetailJSON struct {
	Milestone milestoneJSON        `json:"milestone"`
	State     string               `json:"state"` // qué lista viene en issues: open | closed
	Page      int                  `json:"page"`
	Pages     int                  `json:"pages"`
	Issues    []issueJSON          `json:"issues"`
	Chart     []milestonePointJSON `json:"chart"`
	// ForecastOn (AAAA-MM-DD) es cuándo quedaría sin abiertas al ritmo de las últimas cuatro semanas.
	ForecastOn *string `json:"forecast_on,omitempty"`
	// Proposals son las propuestas puestas en el hito; no cuentan en su avance.
	Proposals milestoneProposalsJSON `json:"proposals"`
}

// milestoneGet es el hito con una página de sus issues (las abiertas, en el orden puesto a mano) y los puntos de la gráfica.
func (a *API) milestoneGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese hito.")
		return
	}
	state := r.URL.Query().Get("state")
	if state != "" && state != "open" && state != "closed" {
		failDetails(w, http.StatusBadRequest, "invalid_request", "state debe ser open o closed.", stateOpenClosed)
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	d, err := a.iss.Issues.MilestoneDetail(r.Context(), cp, id, state, page)
	if errors.Is(err, issues.ErrMilestone) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese hito.")
		return
	} else if err != nil {
		a.failIssue(w, err)
		return
	}
	props, err := a.iss.Issues.MilestoneProposals(r.Context(), cp, id)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := milestoneDetailJSON{Milestone: milestoneView(d.Milestone), State: d.State, Page: d.Page, Pages: d.Pages,
		Issues: []issueJSON{}, Chart: []milestonePointJSON{}, Proposals: milestoneProposalsView(props)}
	for _, i := range d.Issues {
		out.Issues = append(out.Issues, issueView(a.base(org, p), i))
	}
	for _, x := range d.Points {
		out.Chart = append(out.Chart, milestonePointJSON{Day: x.Day.Format(time.DateOnly), Total: x.Total, Closed: x.Closed})
	}
	if d.Forecast != nil {
		on := d.Forecast.Format(time.DateOnly)
		out.ForecastOn = &on
	}
	ok(w, out)
}

type milestoneIn struct {
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	DueOn       *string `json:"due_on,omitempty"`
	State       *string `json:"state,omitempty"` // open | closed
	// MoveOpenTo, solo al cerrar: el id o el título del hito abierto al que pasan las issues abiertas, o «none» (sin hito).
	MoveOpenTo *string `json:"move_open_to,omitempty"`
	// TextVersion, opcional y solo al cambiar: con ella, title y description solo se escriben si siguen siendo los leídos.
	TextVersion *string `json:"text_version,omitempty"`
}

func (a *API) milestoneCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	var in milestoneIn
	if !readJSON(w, r, &in) {
		return
	}
	mi := issues.MilestoneInput{}
	if in.Title != nil {
		mi.Title = *in.Title
	}
	if in.Description != nil {
		mi.Description = *in.Description
	}
	if in.DueOn != nil {
		mi.Due = *in.DueOn
	}
	m, err := a.iss.Issues.CreateMilestone(r.Context(), cp, c.convActor(), mi)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	a.auditProject(r, c, p, audit.MilestoneCreated, "milestone", m.ID.String())
	out := milestoneView(m)
	out.URL = a.base(org, p) + "/hitos/" + out.ID
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

func (a *API) milestoneByID(w http.ResponseWriter, r *http.Request, c caller) (conv.Project, store.Project, issues.Milestone, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return cp, p, issues.Milestone{}, false
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return cp, p, issues.Milestone{}, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err == nil {
		ms, merr := a.iss.Issues.Milestones(r.Context(), cp)
		if merr != nil {
			a.failIssue(w, merr)
			return cp, p, issues.Milestone{}, false
		}
		for _, m := range ms {
			if m.ID == id {
				return cp, p, m, true
			}
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe ese hito.")
	return cp, p, issues.Milestone{}, false
}

func (a *API) milestonePatch(w http.ResponseWriter, r *http.Request, c caller) {
	cp, p, m, good := a.milestoneByID(w, r, c)
	if !good {
		return
	}
	var in milestoneIn
	if !readJSON(w, r, &in) {
		return
	}
	mi := issues.MilestoneInput{Title: m.Title, Description: m.Description}
	if m.Due != nil {
		mi.Due = m.Due.Format("2006-01-02")
	}
	if in.Title != nil {
		mi.Title = *in.Title
	}
	if in.Description != nil {
		mi.Description = *in.Description
	}
	if in.DueOn != nil {
		mi.Due = *in.DueOn
	}
	if in.State != nil && *in.State != "open" && *in.State != "closed" { // antes de cambiar nada
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "state debe ser open o closed.", stateOpenClosed)
		return
	}
	var moveTo *uuid.UUID
	if in.MoveOpenTo != nil {
		if in.State == nil || *in.State != "closed" {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "move_open_to va con state closed.",
				campoerr.Dato{Field: "move_open_to", Expected: "solo con state: closed"})
			return
		}
		to, err := a.iss.Issues.MoveTarget(r.Context(), cp, *in.MoveOpenTo)
		if err == nil {
			err = a.iss.Issues.CheckMoveTarget(r.Context(), cp, m.ID, to)
		}
		if err != nil {
			a.failIssue(w, err)
			return
		}
		moveTo = to
	}
	ctx := r.Context()
	if in.TextVersion != nil && (in.Title != nil || in.Description != nil) {
		if textVersion(m.Title, m.Description) != *in.TextVersion {
			failTextChanged(w)
			return
		}
		ctx = issues.WithSeenMilestone(ctx, m.Title, m.Description) // y otra vez al escribir
	}
	if err := a.iss.Issues.UpdateMilestone(ctx, cp, c.convActor(), m.ID, mi); err != nil {
		a.failIssue(w, err)
		return
	}
	if in.State != nil {
		var err error
		if in.MoveOpenTo != nil {
			_, err = a.iss.Issues.CloseMilestone(r.Context(), cp, c.convActor(), m.ID, moveTo)
		} else {
			err = a.iss.Issues.SetMilestoneOpen(r.Context(), cp, c.convActor(), m.ID, *in.State == "open")
		}
		if err != nil {
			a.failIssue(w, err)
			return
		}
	}
	a.auditProject(r, c, p, audit.MilestoneChanged, "milestone", m.ID.String())
	ms, _ := a.iss.Issues.Milestones(r.Context(), cp)
	for _, x := range ms {
		if x.ID == m.ID {
			ok(w, milestoneView(x))
			return
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe ese hito.")
}

func (a *API) milestoneDelete(w http.ResponseWriter, r *http.Request, c caller) {
	cp, p, m, good := a.milestoneByID(w, r, c)
	if !good {
		return
	}
	if err := a.iss.Issues.DeleteMilestone(r.Context(), cp, c.actor, m.ID); err != nil {
		a.failIssue(w, err)
		return
	}
	a.auditProject(r, c, p, audit.MilestoneDeleted, "milestone", m.ID.String())
	w.WriteHeader(http.StatusNoContent)
}

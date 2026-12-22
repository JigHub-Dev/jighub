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
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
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
}

// SetIssues registra las rutas de issues y hitos.
func (a *API) SetIssues(t IssueTools) {
	a.iss = t
	b := "/api/v1/projects/{org}/{project}"
	a.handle("GET /api/v1/issues", a.any(a.issueSearch))
	a.handle("GET "+b+"/issues", a.any(a.issueList))
	a.handle("POST "+b+"/issues", a.need(a.issueCreate))
	a.handle("GET "+b+"/issues/{number}", a.any(a.readable(a.issueGet)))
	a.handle("POST "+b+"/issues/{number}/transfer", a.need(a.readable(a.issueTransfer)))
	a.handle("PATCH "+b+"/issues/{number}", a.need(a.issuePatch))
	a.handle("POST "+b+"/issues/{number}/comments", a.need(a.issueComment))
	a.handle("POST "+b+"/issues/{number}/reactions", a.need(a.issueReact))
	a.handle("DELETE "+b+"/issues/{number}/reactions", a.need(a.issueUnreact))
	a.handle("PUT "+b+"/issues/{number}/subscription", a.need(a.issueSubscribe))
	a.handle("DELETE "+b+"/issues/{number}/subscription", a.need(a.issueUnsubscribe))
	a.handle("GET "+b+"/issue-templates", a.any(a.issueTemplates))
	a.handle("GET "+b+"/milestones", a.any(a.milestoneList))
	a.handle("POST "+b+"/milestones", a.need(a.milestoneCreate))
	a.handle("PATCH "+b+"/milestones/{id}", a.need(a.milestonePatch))
	a.handle("DELETE "+b+"/milestones/{id}", a.need(a.milestoneDelete))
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
	Comments    int            `json:"comments"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	ClosedAt    *time.Time     `json:"closed_at,omitempty"`
	ClosedByTx  uint64         `json:"closed_by_tx,omitempty"`
	// Solo en el detalle: el proyecto del land que lo cerró si no es el del issue (`fixes otro#12`), y a dónde se transfirió.
	ClosedByProject string        `json:"closed_by_project,omitempty"`
	MovedTo         *movedJSON    `json:"moved_to,omitempty"`
	URL             string        `json:"url"`
	Body            *string       `json:"body,omitempty"`
	Thread          []commentJSON `json:"thread,omitempty"`
	Lands           []landJSON    `json:"lands,omitempty"`

	// Sub-issues y dependencias (issues_relations.go): los escalares van siempre; las listas, en el detalle y tras un PATCH.
	Parent          int        `json:"parent,omitempty"`
	SubIssuesTotal  int        `json:"sub_issues_total"`
	SubIssuesClosed int        `json:"sub_issues_closed"`
	Blocked         bool       `json:"blocked"`
	SubIssues       *[]refJSON `json:"sub_issues,omitempty"`
	BlockedBy       *[]refJSON `json:"blocked_by,omitempty"`
	Blocking        *[]refJSON `json:"blocking,omitempty"`
	Warnings        []string   `json:"warnings,omitempty"`

	// Solo en el detalle y con token: si quien llama sigue el issue (`subscribed`), lo silenció (`muted`) o no tiene nada.
	Subscription string `json:"subscription,omitempty"`
}

type commentJSON struct {
	ID         string       `json:"id"`
	Author     assigneeJSON `json:"author"`
	Body       string       `json:"body"`
	HiddenText bool         `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	CreatedAt  time.Time    `json:"created_at"`
	Reply      bool         `json:"reply,omitempty"`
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
}

type milestoneJSON struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	DueOn       *string `json:"due_on"`
	State       string  `json:"state"`
	Open        int     `json:"open_issues"`
	Closed      int     `json:"closed_issues"`
	Progress    int     `json:"progress"` // porcentaje de cerrados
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
		ClosedAt: i.ClosedAt, Milestone: i.MilestoneTitle, URL: base + "/issues/" + strconv.Itoa(i.Number),
		Assignees: []assigneeJSON{}, Labels: []labelJSON{},
		Parent: i.Parent, SubIssuesTotal: i.SubTotal, SubIssuesClosed: i.SubClosed, Blocked: i.Blocked(),
	}
	if i.Open() {
		j.Status = i.Status
	}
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

func (a *API) issueNumber(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n <= 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese issue.")
		return 0, false
	}
	return n, true
}

func (a *API) failIssue(w http.ResponseWriter, err error) {
	if failLimit(w, err) {
		return
	}
	switch {
	case errors.Is(err, issues.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe ese issue.")
	case errors.Is(err, issues.ErrLocked), errors.Is(err, conv.ErrLocked):
		fail(w, http.StatusForbidden, "locked", err.Error())
	case errors.Is(err, issues.ErrAuthorLocked):
		fail(w, http.StatusForbidden, "locked", err.Error())
	case errors.Is(err, issues.ErrAuthorReason):
		fail(w, http.StatusBadRequest, "invalid_request", "Falta comment: "+err.Error()+".")
	case errors.Is(err, issues.ErrAuthorClosed), errors.Is(err, issues.ErrAuthorMoved):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, issues.ErrState), errors.Is(err, issues.ErrPinLimit), errors.Is(err, issues.ErrTransferred), errors.Is(err, issues.ErrTransferChanged):
		fail(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, conv.ErrBadEmoji), errors.Is(err, conv.ErrBadSubscription):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, conv.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe ese comentario en este issue.")
	case errors.Is(err, issues.ErrTitle), errors.Is(err, issues.ErrReason), errors.Is(err, issues.ErrDuplicate), errors.Is(err, issues.ErrAssignee),
		errors.Is(err, issues.ErrMilestone), errors.Is(err, issues.ErrMilestoneDue), errors.Is(err, issues.ErrMilestoneTit), errors.Is(err, issues.ErrKind),
		errors.Is(err, issues.ErrStatus), errors.Is(err, issues.ErrLockReason), errors.Is(err, issues.ErrTransferSame), errors.Is(err, issues.ErrTransferProject), errors.Is(err, conv.ErrEmpty), errors.Is(err, conv.ErrTooLong),
		errors.Is(err, labels.ErrNotFound):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, issues.ErrMilestoneDup), errors.Is(err, issues.ErrParentCycle), errors.Is(err, issues.ErrDepth), errors.Is(err, issues.ErrBlockCycle):
		fail(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, issues.ErrSelfRelation), errors.Is(err, issues.ErrRelation):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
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
	limit, skip, good := issueCursor(w, r)
	if !good {
		return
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
	if m, moved, err := a.iss.Issues.MovedTo(r.Context(), cp.ID, n); err == nil && moved && conv.CanRead(r.Context(), cp.ID, m.ToProjectID) {
		j.MovedTo = &movedJSON{Project: m.ToProject, Number: m.ToNumber, URL: a.base(org, store.Project{Slug: m.ToProject}) + "/issues/" + strconv.Itoa(m.ToNumber)}
	}
	if err := a.relationsInto(r.Context(), cp, n, &j); err != nil {
		a.failIssue(w, err)
		return
	}
	if !c.actor.IsAnonymous() {
		if sub, err := a.iss.Issues.SubscriptionOf(r.Context(), cp, n, c.actor.ID); err == nil {
			j.Subscription = sub.State
		}
	}
	if r, good = a.talk(w, r, a.iss.Conv, issues.Subject(cp, n)); !good {
		return
	}
	cv, err := a.iss.Conv.Load(r.Context(), issues.Subject(cp, n), conv.Viewer{})
	if err != nil {
		a.failIssue(w, err)
		return
	}
	body := cv.Description.Raw
	j.Body = &body
	j.HiddenText = j.HiddenText || hiddenMarkdown(body, cv.Description.HTML)
	j.Comments = cv.Count
	for _, e := range cv.Entries {
		if e.Thread == nil {
			continue
		}
		add := func(cm conv.Comment, reply bool) {
			if cm.Deleted {
				return
			}
			j.Thread = append(j.Thread, commentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.Author.Name, Kind: kindOf(cm.Author.Kind)}, Body: cm.Raw, HiddenText: hiddenMarkdown(cm.Raw, cm.HTML), CreatedAt: cm.CreatedAt, Reply: reply})
		}
		add(e.Thread.Root, false)
		for _, rp := range e.Thread.Replies {
			add(rp, true)
		}
	}
	lands, err := a.iss.Issues.Lands(r.Context(), cp, n)
	if err == nil {
		for _, l := range lands {
			if l.Hidden { // de un proyecto que no se lee: ni su número ni el que lo revirtió
				j.Lands = append(j.Lands, landJSON{Rel: l.Rel, State: l.State, Hidden: true})
				continue
			}
			j.Lands = append(j.Lands, landJSON{Tx: l.Tx, Rel: l.Rel, State: l.State, Agent: l.Agent, Motive: l.Motive, RevertedBy: l.RevertedBy, Project: l.Project})
		}
	}
	ok(w, j)
}

type issueIn struct {
	Title       *string   `json:"title,omitempty"`
	Body        *string   `json:"body,omitempty"`
	Kind        *string   `json:"kind,omitempty"`
	State       *string   `json:"state,omitempty"`        // open | closed
	Comment     *string   `json:"comment,omitempty"`      // solo con state=open: obligatorio para quien lo abrió (sin triaje) si lo cerró un cambio
	StateReason *string   `json:"state_reason,omitempty"` // resolved | not_planned | duplicate
	DuplicateOf *int      `json:"duplicate_of,omitempty"`
	Labels      *[]string `json:"labels,omitempty"`
	Assignees   *[]string `json:"assignees,omitempty"`
	Milestone   *string   `json:"milestone,omitempty"` // título; "" lo quita
	Status      *string   `json:"status,omitempty"`    // todo | doing | review
	Locked      *bool     `json:"locked,omitempty"`
	LockReason  *string   `json:"lock_reason,omitempty"`
	Accepted    *bool     `json:"accepted,omitempty"`
	Pinned      *bool     `json:"pinned,omitempty"`     // fijar o desfijar (hasta 3 por proyecto; un cerrado no se fija)
	Parent      *int      `json:"parent,omitempty"`     // número del padre; 0 lo quita
	SubIssues   *[]int    `json:"sub_issues,omitempty"` // números de los hijos (reemplaza a los actuales)
	BlockedBy   *[]int    `json:"blocked_by,omitempty"` // los que lo bloquean
	Blocking    *[]int    `json:"blocking,omitempty"`   // los que él bloquea
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", "El cuerpo debe ser JSON válido.")
		return false
	}
	return true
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
	if !a.useTemplate(w, r, p, cp, in, &ci, a.base(org, p)+"/issues/nuevo") {
		return
	}
	triage := a.can(r.Context(), c, authz.ProjectLand, p)
	if triage {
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
			m, err := a.iss.Issues.MilestoneByTitle(r.Context(), cp, *in.Milestone)
			if err != nil {
				a.failIssue(w, err)
				return
			}
			ci.MilestoneID = &m.ID
		}
	} else if in.Labels != nil || in.Assignees != nil || in.Milestone != nil {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	i, err := a.iss.Issues.Create(r.Context(), cp, c.convActor(), ci)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	full, err := a.iss.Issues.Load(r.Context(), cp, i.Number)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(issueView(a.base(store.Organization{Slug: cp.OrgSlug}, p), full))
}

func (a *API) labelIDs(ctx context.Context, cp conv.Project, names []string) ([]uuid.UUID, error) {
	all, err := a.iss.Labels.Effective(ctx, cp)
	if err != nil {
		return nil, err
	}
	by := map[string]uuid.UUID{}
	for _, l := range all {
		by[strings.ToLower(l.Name)] = l.ID
	}
	var out []uuid.UUID
	for _, n := range names {
		id, found := by[strings.ToLower(strings.TrimSpace(n))]
		if !found {
			return nil, labels.ErrNotFound
		}
		out = append(out, id)
	}
	return out, nil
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
	if !triage && (in.Labels != nil || in.Assignees != nil || in.Milestone != nil || in.Kind != nil || in.Status != nil || in.Locked != nil || in.Accepted != nil || in.Pinned != nil || in.touchesRelations()) {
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
	if in.State != nil && *in.State != "open" && *in.State != "closed" { // antes de cambiar nada
		fail(w, http.StatusUnprocessableEntity, "invalid", "state debe ser open o closed.")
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
			fail(w, http.StatusBadRequest, "invalid_request", "comment solo se usa al reabrir (state: open).")
			return
		}
		if comment != "" && !step(conv.CheckText(ctx, comment)) {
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
	warn := ""
	if in.Title != nil && !step(a.iss.Issues.SetTitleAs(ctx, cp, n, actor, triage, *in.Title)) {
		return
	}
	if in.Body != nil && !step(a.iss.Conv.SetDescription(conv.WithGuard(ctx, a.iss.Issues.TextGuard(cp, n, actor, triage, false)), issues.Subject(cp, n), actor, *in.Body)) {
		return
	}
	if in.Kind != nil && !step(a.iss.Issues.SetKind(ctx, cp, n, actor, *in.Kind)) {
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
		for _, id := range want {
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
	if in.Milestone != nil {
		if *in.Milestone == "" {
			if !step(a.iss.Issues.SetMilestone(ctx, cp, n, actor, nil)) {
				return
			}
		} else {
			m, err := a.iss.Issues.MilestoneByTitle(ctx, cp, *in.Milestone)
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
			if err := a.iss.Issues.Close(ctx, cp, n, actor, reason, of); err != nil && !errors.Is(err, issues.ErrState) {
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
	if warn != "" {
		j.Warnings = append(j.Warnings, warn)
	}
	ok(w, j)
}

func (a *API) issueComment(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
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
	_ = json.NewEncoder(w).Encode(commentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.AuthorName, Kind: kindOf(cm.AuthorKind)}, Body: cm.Body, CreatedAt: cm.CreatedAt.Time})
}

func milestoneView(m issues.Milestone) milestoneJSON {
	j := milestoneJSON{ID: m.ID.String(), Title: m.Title, Description: m.Description, State: m.State, Open: m.Open, Closed: m.Closed, Progress: m.Percent()}
	if m.Due != nil {
		d := m.Due.Format("2006-01-02")
		j.DueOn = &d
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

type milestoneIn struct {
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	DueOn       *string `json:"due_on,omitempty"`
	State       *string `json:"state,omitempty"` // open | closed
}

func (a *API) milestoneCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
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
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(milestoneView(m))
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
	cp, _, m, good := a.milestoneByID(w, r, c)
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
		fail(w, http.StatusUnprocessableEntity, "invalid", "state debe ser open o closed.")
		return
	}
	if err := a.iss.Issues.UpdateMilestone(r.Context(), cp, c.convActor(), m.ID, mi); err != nil {
		a.failIssue(w, err)
		return
	}
	if in.State != nil {
		if err := a.iss.Issues.SetMilestoneOpen(r.Context(), cp, m.ID, *in.State == "open"); err != nil {
			a.failIssue(w, err)
			return
		}
	}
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
	cp, _, m, good := a.milestoneByID(w, r, c)
	if !good {
		return
	}
	if err := a.iss.Issues.DeleteMilestone(r.Context(), cp, m.ID); err != nil {
		a.failIssue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

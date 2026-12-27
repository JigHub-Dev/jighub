package api

// El pedido es de dos formas, sin tabla propia. El automático es lo que entró desde una misma conversación
// (internal/issues/pedido_auto.go): nadie crea nada. Y quien quiera puede usar un issue con sus sub-issues como pedido
// (internal/issues/pedido.go), que además dice en qué va cada tarea.
//
//	GET   .../auto-requests                 los pedidos automáticos
//	POST  .../auto-requests/{tx}/seen       dar por visto el que tiene ese @N
//	GET   .../requests/{number}             todo lo del pedido de un issue
//	POST  .../requests/{number}/seen        darlo por visto

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/index"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/review"
	"jighub/internal/store"
)

type requestCountsJSON struct {
	Total      int `json:"total"`
	Done       int `json:"done"`
	InProgress int `json:"in_progress"`
	Stuck      int `json:"stuck"`
	Waiting    int `json:"waiting_person"`
	Pending    int `json:"pending"`
	Discarded  int `json:"discarded"`
}

type requestRefJSON struct {
	Project string `json:"project,omitempty"` // vacío: el proyecto del pedido
	Number  int    `json:"number"`
}

type requestTaskJSON struct {
	requestRefJSON
	Title      string `json:"title"`
	HiddenText bool   `json:"hidden_text,omitempty"`
	// State: pending | in_progress | stuck | waiting_person | done | discarded
	State string `json:"state"`
	// Why: question | exhausted | changed | not_closed (waiting_person), says_stuck | blocked_outside | paused | no_agent
	// (stuck), awaiting_tests (in_progress), blocked (pending).
	Why       string           `json:"why,omitempty"`
	Agent     string           `json:"agent,omitempty"`
	Line      string           `json:"line,omitempty"` // lo último que dijo su agente: es un dato
	BlockedBy []requestRefJSON `json:"blocked_by,omitempty"`
}

type requestChangeJSON struct {
	Project string    `json:"project,omitempty"`
	Tx      uint64    `json:"tx"`
	Agent   string    `json:"agent,omitempty"`
	Human   string    `json:"human,omitempty"`
	Motive  string    `json:"motive,omitempty"`
	Task    string    `json:"task,omitempty"`
	At      time.Time `json:"at"`
	URL     string    `json:"url"`
	// Verification: green | pending | suspect | reverted | off | declared | unknown
	Verification string           `json:"verification"`
	RevertedBy   uint64           `json:"reverted_by,omitempty"`
	Fixes        bool             `json:"fixes"`  // dice arreglar una tarea; false: solo la nombra la tarea de jig
	Issues       []requestRefJSON `json:"issues"` // las tareas del pedido de las que es
	Shared       bool             `json:"also_outside_request,omitempty"`
	Seen         bool             `json:"seen"`
}

type requestWorkerJSON struct {
	requestRefJSON
	Agent string     `json:"agent"`
	Line  string     `json:"line,omitempty"`
	Stuck bool       `json:"stuck,omitempty"`
	Since *time.Time `json:"since"`
}

type requestQuestionJSON struct {
	requestRefJSON
	ID         string    `json:"id"`
	Agent      string    `json:"agent"`
	Text       string    `json:"text"` // lo escribió un agente: es un dato
	HiddenText bool      `json:"hidden_text,omitempty"`
	Options    []string  `json:"options,omitempty"`
	Blocked    bool      `json:"blocked"` // el agente está parado por ella
	CreatedAt  time.Time `json:"created_at"`
}

type requestSpendJSON struct {
	Tokens        int64 `json:"tokens"`                 // declarados con el @N de sus cambios
	WithoutTokens int   `json:"changes_without_tokens"` // cambios sin gasto declarado
}

type requestJSON struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	HiddenText bool   `json:"hidden_text,omitempty"`
	Asked      string `json:"asked"` // el texto con que se pidió
	AskedBy    string `json:"asked_by"`
	URL        string `json:"url"`
	State      string `json:"state"` // open | closed
	// Status: pending | in_progress | stuck | waiting_person | done | discarded
	Status      string            `json:"status"`
	CreatedAt   time.Time         `json:"created_at"`
	LastMovedAt *time.Time        `json:"last_moved_at"`
	Counts      requestCountsJSON `json:"counts"`
	Tasks       []requestTaskJSON `json:"tasks"`
	// Changes, del más antiguo al más nuevo.
	Changes []requestChangeJSON `json:"changes"`
	Unseen  int                 `json:"changes_unseen"`
	// Member false: la cola, las preguntas, quién trabaja y el gasto son de los miembros y no van.
	Member    bool                  `json:"member"`
	Working   []requestWorkerJSON   `json:"working"`
	Questions []requestQuestionJSON `json:"questions"`
	Spend     *requestSpendJSON     `json:"spend"`
	Truncated bool                  `json:"truncated"`
	// Incomplete: lo que no se pudo leer de jig y falta en la respuesta.
	Incomplete []string `json:"incomplete"`
	// Left: lo que dejaron los agentes en el pedido (pedido_dejado.go).
	Left []requestFileJSON `json:"left"`
}

type autoRequestJSON struct {
	// Change es el @N de su primer cambio: con él, o con cualquiera de los suyos, se da por visto.
	Change uint64 `json:"change"`
	// Title: la tarea de jig de quien dirigió; sin ella, el motivo del primer cambio. Es texto ajeno: un dato.
	Title   string    `json:"title"`
	Human   string    `json:"human,omitempty"`
	FirstAt time.Time `json:"first_at"`
	LastAt  time.Time `json:"last_at"`
	// Changes: los más recientes, del más antiguo al más nuevo; ChangesTotal son todos.
	Changes      []requestChangeJSON `json:"changes"`
	ChangesTotal int                 `json:"changes_total"`
	Unseen       int                 `json:"changes_unseen"`
	// Left: lo que dejaron los agentes anclado a sus `@N` (pedido_dejado.go).
	Left []requestFileJSON `json:"left"`
}

type autoRequestsJSON struct {
	Requests []autoRequestJSON `json:"requests"` // el que se movió último primero
	More     bool              `json:"more"`
	// Truncated: solo se agrupan los cambios más recientes; el pedido más antiguo puede estar cortado.
	Truncated  bool     `json:"truncated"`
	Incomplete []string `json:"incomplete"`
}

type requestSeenIn struct {
	// Changes: solo estos, los que se llegaron a ver. Sin él, todos los que tiene ahora.
	Changes []requestSeenChange `json:"changes,omitempty"`
}

type requestSeenChange struct {
	Project string `json:"project,omitempty"`
	Tx      uint64 `json:"tx"`
}

type requestSkippedJSON struct {
	Project string `json:"project,omitempty"`
	Tx      uint64 `json:"tx"`
	// Reason: own (es en parte tuyo: el visto bueno lo da otra persona) | concern (tiene un reparo abierto) | reverted |
	// no_permission | limit (tope de revisiones: repite más tarde) | error
	Reason string `json:"reason"`
}

type requestSeenJSON struct {
	Seen     int `json:"seen"`     // cambios que quedan dados por vistos
	Approved int `json:"approved"` // de ellos, con tu visto bueno (revisión), ya fuera de antes o de ahora
	// NotApproved: vistos, pero sin tu visto bueno, y por qué.
	NotApproved []requestSkippedJSON `json:"not_approved"`
	Unseen      int                  `json:"changes_unseen"`
}

// requestView lee el pedido y lo que de él está en jig. viewer es la cuenta que mira.
func (a *API) requestView(ctx context.Context, c caller, cp conv.Project, n int) (issues.Pedido, map[uuid.UUID]store.Project, map[uuid.UUID]jigd.VerifyFull, []string, error) {
	viewer := uuid.Nil
	if !c.actor.IsAnonymous() {
		viewer = c.actor.ID
	}
	x, err := a.iss.Issues.Pedido(ctx, cp, n, viewer)
	if err != nil {
		return x, nil, nil, nil, err
	}
	projects := map[uuid.UUID]store.Project{}
	load := func(id uuid.UUID) (store.Project, error) {
		if p, had := projects[id]; had {
			return p, nil
		}
		p, err := a.d.Q.GetProjectByID(ctx, id)
		if err == nil {
			projects[id] = p
		}
		return p, err
	}
	var incomplete []string
	unread := func(what, project string, err error) {
		slog.WarnContext(ctx, "api: pedido, fuente sin leer", "fuente", what, "proyecto", project, "error", err)
		if !slices.Contains(incomplete, what) {
			incomplete = append(incomplete, what)
		}
	}
	slugs := map[uuid.UUID]string{cp.ID: cp.Slug}
	for _, t := range x.Tasks {
		if t.Project != "" {
			slugs[t.ProjectID] = t.Project
		}
	}
	// Las carpetas son de miembros: AddFolders no añade nada a quien no lo es, y aquí ni se piden.
	for id, slug := range slugs {
		if a.t.JD == nil || !x.Root.Open() || !conv.IsMember(ctx, id) {
			continue
		}
		p, err := load(id)
		if err != nil {
			return x, nil, nil, nil, err
		}
		if p.JigdUnlinkedName != nil || p.JigdDoubtMs != nil {
			continue
		}
		f, err := a.t.JD.Folders(ctx, p.JigdProject)
		if err != nil {
			unread("carpetas", slug, err)
			continue
		}
		x.AddFolders(ctx, id, slug, f)
	}
	verify := map[uuid.UUID]jigd.VerifyFull{}
	for _, ch := range x.Changes {
		id := ch.Project.ID
		if _, had := verify[id]; had || a.t.JD == nil {
			continue
		}
		p, err := load(id)
		if err != nil {
			return x, nil, nil, nil, err
		}
		if p.JigdUnlinkedName != nil || p.JigdDoubtMs != nil {
			continue
		}
		v, err := a.t.JD.VerifyFull(ctx, p.JigdProject)
		if err != nil {
			unread("verificación", ch.Project.Slug, err)
			continue
		}
		verify[id] = v
	}
	return x, projects, verify, incomplete, nil
}

func requestRef(r issues.PedidoRef) requestRefJSON {
	return requestRefJSON{Project: r.Project, Number: r.Number}
}

func (a *API) requestGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	x, _, verify, incomplete, err := a.requestView(ctx, c, cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	asked, err := a.iss.Conv.Description(ctx, issues.Subject(cp, n))
	if err != nil {
		failPage(w, err)
		return
	}
	root := x.Root
	counts := x.Counts()
	out := requestJSON{Number: root.Number, Title: root.Title, HiddenText: hiddenLines(root.Title) || hiddenMarkdown(asked.Raw, asked.HTML),
		Asked: cmp.Or(asked.Raw, root.Title), AskedBy: root.Author.Name, URL: a.base(org, p) + "/issues/" + strconv.Itoa(root.Number),
		State: root.State, Status: x.Status(), CreatedAt: root.CreatedAt, LastMovedAt: optionalTime(x.LastMovedAt),
		Counts: requestCountsJSON{Total: counts.Total, Done: counts.Done, InProgress: counts.InProgress, Stuck: counts.Stuck, Waiting: counts.Waiting,
			Pending: counts.Pending, Discarded: counts.Discarded},
		Tasks: []requestTaskJSON{}, Changes: []requestChangeJSON{}, Unseen: x.Unseen(), Member: x.Member, Working: []requestWorkerJSON{},
		Questions: []requestQuestionJSON{}, Truncated: x.Truncated, Incomplete: append([]string{}, incomplete...)}
	for _, t := range x.Tasks {
		j := requestTaskJSON{requestRefJSON: requestRef(t.PedidoRef), Title: t.Title, HiddenText: hiddenLines(t.Title), State: t.State, Why: t.Why,
			Agent: t.Agent, Line: t.Line}
		for _, b := range t.BlockedBy {
			j.BlockedBy = append(j.BlockedBy, requestRef(b))
		}
		out.Tasks = append(out.Tasks, j)
	}
	for _, ch := range x.Changes {
		v, read := verify[ch.Project.ID]
		out.Changes = append(out.Changes, a.requestChange(org, cp, ch, v, read))
	}
	for _, k := range x.Working {
		out.Working = append(out.Working, requestWorkerJSON{requestRefJSON: requestRef(k.PedidoRef), Agent: k.Agent, Line: k.Line, Stuck: k.Stuck,
			Since: optionalTime(k.Since)})
	}
	for _, q := range x.Questions {
		out.Questions = append(out.Questions, requestQuestionJSON{requestRefJSON: requestRef(q.PedidoRef), ID: q.Question.ID.String(), Agent: q.Question.Agent,
			Text: q.Question.Text, HiddenText: q.Question.Hidden, Options: q.Question.Options, Blocked: q.Question.Blocked, CreatedAt: q.Question.CreatedAt})
	}
	if x.Member {
		out.Spend = &requestSpendJSON{Tokens: x.Tokens, WithoutTokens: x.WithoutTokens}
	}
	left, err := a.iss.Issues.LeftOf(ctx, cp, n, x.PedidoChanges)
	if err != nil {
		failPage(w, err)
		return
	}
	out.Left = a.requestFiles(org, p, left)
	ok(w, out)
}

// requestChange es un cambio de un pedido; read dice si v se pudo leer de jig.
func (a *API) requestChange(org store.Organization, of conv.Project, ch issues.PedidoChange, v jigd.VerifyFull, read bool) requestChangeJSON {
	j := requestChangeJSON{Project: a.otherSlug(of, ch.Project), Tx: ch.Tx, Agent: ch.Agent, Human: ch.Human, Motive: ch.Motive, Task: ch.Task,
		At: ch.At, URL: a.base(org, store.Project{Slug: ch.Project.Slug}) + "/cambio/" + strconv.FormatUint(ch.Tx, 10),
		Verification: "unknown", RevertedBy: ch.RevertedBy, Fixes: ch.Claims, Issues: []requestRefJSON{}, Shared: ch.Shared, Seen: ch.Seen}
	switch {
	case read:
		j.Verification = issues.ChangeVerification(v, ch.Tx, ch.RevertedBy, ch.Declared)
	case ch.RevertedBy > 0:
		j.Verification = issues.VerifiedReverted
	case ch.Declared:
		j.Verification = issues.VerifiedDeclared
	}
	for _, ref := range ch.Issues {
		j.Issues = append(j.Issues, requestRef(ref))
	}
	return j
}

// otherSlug es el slug de project si no es el del pedido.
func (a *API) otherSlug(of, project conv.Project) string {
	if of.ID == project.ID {
		return ""
	}
	return project.Slug
}

func (a *API) requestSeen(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if r, good = a.seeingPerson(w, r, c, p); !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	all, err := a.iss.Issues.PedidoChanges(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	a.markSeen(w, r, c, cp, all.Changes)
}

// seeingPerson comprueba que quien pide puede dar por visto algo de este proyecto: una persona con project.comment.
func (a *API) seeingPerson(w http.ResponseWriter, r *http.Request, c caller, p store.Project) (*http.Request, bool) {
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return r, false
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Dar por visto es de una persona: un agente no ve en nombre de nadie.")
		return r, false
	}
	return a.gateWrite(w, r, c, p, community.ActComment)
}

// markSeen da por vistos los cambios de all (o los que diga el cuerpo, que tienen que ser suyos) y deja el visto bueno.
func (a *API) markSeen(w http.ResponseWriter, r *http.Request, c caller, cp conv.Project, all []issues.PedidoChange) {
	var in requestSeenIn
	if !readBody(w, r, &in, bodyRules{max: 256 << 10, strict: true, optional: true}) {
		return
	}
	chosen := all
	if in.Changes != nil {
		chosen = nil
		for _, want := range in.Changes {
			k := slices.IndexFunc(all, func(ch issues.PedidoChange) bool {
				return ch.Tx == want.Tx && a.otherSlug(cp, ch.Project) == strings.TrimSpace(want.Project)
			})
			if k < 0 {
				fail(w, http.StatusUnprocessableEntity, "invalid", "changes: el @"+strconv.FormatUint(want.Tx, 10)+" no es de este pedido. No se marcó nada.")
				return
			}
			chosen = append(chosen, all[k])
		}
	}
	if err := a.iss.Issues.MarkChangesSeen(r.Context(), c.actor.ID, chosen); err != nil {
		a.failIssue(w, err)
		return
	}
	left, err := a.iss.Issues.CountUnseen(r.Context(), c.actor.ID, all) // lo visto antes también cuenta
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := requestSeenJSON{Seen: len(chosen), NotApproved: []requestSkippedJSON{}, Unseen: left}
	a.approveSeen(r, c, cp, chosen, &out)
	ok(w, out)
}

const (
	autoRequestsShown = 30
	autoChangesShown  = 100
)

// refreshLands pone al día el índice del tronco: un agente deja cosas justo después de entrar su cambio.
func (a *API) refreshLands(ctx context.Context, p store.Project) {
	if a.t.JD == nil || p.JigdUnlinkedName != nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, landRefreshBudget)
	defer cancel()
	if _, _, err := index.Refresh(cctx, a.d.Q, a.t.JD, p); err != nil {
		slog.WarnContext(ctx, "api: índice del tronco sin poner al día", "proyecto", p.Slug, "error", err)
	}
}

// autoRequests lee los pedidos automáticos del proyecto, poniendo antes al día el índice del tronco como la lista de cambios.
func (a *API) autoRequests(ctx context.Context, c caller, p store.Project, cp conv.Project) (issues.AutoRequests, error) {
	a.refreshLands(ctx, p)
	viewer := uuid.Nil
	if !c.actor.IsAnonymous() {
		viewer = c.actor.ID
	}
	return a.iss.Issues.AutoRequests(ctx, cp, viewer)
}

func (a *API) autoRequestList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	x, err := a.autoRequests(ctx, c, p, cp)
	if err != nil {
		failPage(w, err)
		return
	}
	out := autoRequestsJSON{Requests: []autoRequestJSON{}, More: len(x.Requests) > autoRequestsShown, Truncated: x.Truncated, Incomplete: []string{}}
	var v jigd.VerifyFull
	read := false
	if a.t.JD != nil && p.JigdUnlinkedName == nil && p.JigdDoubtMs == nil && len(x.Requests) > 0 {
		if v, err = a.t.JD.VerifyFull(ctx, p.JigdProject); err != nil {
			slog.WarnContext(ctx, "api: pedidos sin verificación", "proyecto", p.Slug, "error", err)
			out.Incomplete = append(out.Incomplete, "verificación")
		} else {
			read = true
		}
	}
	// Lo dejado se lee de una vez para todos y se reparte por el @N al que está anclado.
	shown := x.Requests[:min(len(x.Requests), autoRequestsShown)]
	owner := map[uint64]int{}
	var txs []int64
	for i, q := range shown {
		for _, ch := range q.Changes {
			owner[ch.Tx] = i
			txs = append(txs, int64(ch.Tx))
		}
	}
	left, err := a.iss.Issues.LeftOnChanges(ctx, cp, txs)
	if err != nil {
		failPage(w, err)
		return
	}
	byRequest := make([][]issues.LeftFile, len(shown))
	for _, f := range left {
		if i, found := owner[f.Change]; found {
			byRequest[i] = append(byRequest[i], f)
		}
	}
	for i, q := range shown {
		j := autoRequestJSON{Left: a.requestFiles(org, p, byRequest[i]), Change: q.ID, Title: q.Title, Human: q.Human, FirstAt: q.First, LastAt: q.Last, Changes: []requestChangeJSON{},
			ChangesTotal: len(q.Changes), Unseen: q.Unseen()}
		for _, ch := range q.Changes[max(0, len(q.Changes)-autoChangesShown):] {
			j.Changes = append(j.Changes, a.requestChange(org, cp, ch, v, read))
		}
		out.Requests = append(out.Requests, j)
	}
	ok(w, out)
}

func (a *API) autoRequestSeen(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if r, good = a.seeingPerson(w, r, c, p); !good {
		return
	}
	tx, err := strconv.ParseUint(r.PathValue("tx"), 10, 64)
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No hay ese cambio.")
		return
	}
	x, err := a.autoRequests(r.Context(), c, p, cp)
	if err != nil {
		failPage(w, err)
		return
	}
	for _, q := range x.Requests {
		if slices.ContainsFunc(q.Changes, func(ch issues.PedidoChange) bool { return ch.Tx == tx }) {
			a.markSeen(w, r, c, cp, q.Changes)
			return
		}
	}
	fail(w, http.StatusNotFound, "not_found", "Ese @N no está en ningún pedido automático reciente.")
}

// approveSeen deja el visto bueno de quien mira en los cambios que ya marcó como vistos, donde la norma de las revisiones lo
// admite; de los demás dice por qué no. No cambia quién puede aprobar qué: lo que aquí se salta tampoco se podría dar a mano.
func (a *API) approveSeen(r *http.Request, c caller, cp conv.Project, changes []issues.PedidoChange, out *requestSeenJSON) {
	ctx := r.Context()
	limited := false
	for _, ch := range changes {
		skip := func(why string) {
			out.NotApproved = append(out.NotApproved, requestSkippedJSON{Project: a.otherSlug(cp, ch.Project), Tx: ch.Tx, Reason: why})
		}
		if !ch.Standing() {
			skip("reverted")
			continue
		}
		p, err := a.d.Q.GetProjectByID(ctx, ch.Project.ID)
		if err != nil || a.t.Reviews == nil {
			skip("error")
			continue
		}
		if !a.can(ctx, c, authz.ProjectLand, p) {
			skip("no_permission")
			continue
		}
		if limited {
			skip("limit")
			continue
		}
		why, err := a.t.Reviews.ApproveIfFits(a.triageCtx(r, c, p), ch.Project, p.JigdProject, ch.Tx, c.convActor())
		switch {
		case errors.Is(err, review.ErrOwnChange):
			skip(review.SkipOwn)
		case accounts.KindOf(err) == accounts.KindRate:
			limited = true
			skip("limit")
		case err != nil:
			slog.WarnContext(ctx, "api: pedido, visto bueno sin dar", "proyecto", p.Slug, "tx", ch.Tx, "error", err)
			skip("error")
		case why == "" || why == review.SkipAlready:
			out.Approved++
		default:
			skip(why)
		}
	}
}

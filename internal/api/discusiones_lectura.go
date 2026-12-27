package api

// Leer y escribir discusiones por la API. Un agente las lee, las abre, comenta y edita las suyas como una persona (cuentan en los
// cupos de quien responde por él); votar sigue siendo solo de personas (discusiones.go). Las reglas son las de la web: apagadas no existen,
// una oculta solo la ve quien mantiene y una bloqueada no admite respuestas.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/antes"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/codesearch"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

const discussionsBase = "/api/v1/projects/{org}/{project}/discussions"

// maxDiscussionList son las discusiones que se recorren en una lista.
const maxDiscussionList = 500

// discussionLike deja el texto buscado como texto, no como patrón de ILIKE.
var discussionLike = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

type discussionJSON struct {
	Number         int          `json:"number"`
	Title          string       `json:"title"`
	Category       string       `json:"category"` // slug
	State          string       `json:"state"`    // abierta o cerrada
	Locked         bool         `json:"locked,omitempty"`
	Pinned         bool         `json:"pinned,omitempty"`
	Author         assigneeJSON `json:"author"`
	Votes          int          `json:"votes"`
	Labels         []labelJSON  `json:"labels"`
	URL            string       `json:"url"`
	CreatedAt      time.Time    `json:"created_at"`
	LastActivityAt time.Time    `json:"last_activity_at"`
	StateReason    string       `json:"state_reason,omitempty"` // resolved, outdated o duplicate
	DuplicateOf    int          `json:"duplicate_of,omitempty"` // número de la original; solo si quien llama la puede ver

	// Solo en la ficha de una. TextVersion es la marca del título y el texto (`text_version` en PATCH).
	TextVersion      string        `json:"text_version,omitempty"`
	Body             *string       `json:"body,omitempty"`
	HiddenText       bool          `json:"hidden_text,omitempty"`
	AnswerCommentID  string        `json:"answer_comment_id,omitempty"`
	Answered         *bool         `json:"answered,omitempty"` // solo en preguntas: si tiene respuesta aceptada a la vista
	Snippet          string        `json:"snippet,omitempty"`  // con q: el trozo del texto o de una respuesta que coincide
	Comments         int           `json:"comments,omitempty"`
	Thread           []commentJSON `json:"thread,omitempty"`
	ThreadNextCursor string        `json:"thread_next_cursor,omitempty"`
	Subscription     string        `json:"subscription,omitempty"` // de quien llama: subscribed o muted
	WhyNotified      []string      `json:"why_notified,omitempty"` // en la ficha: por qué le llegan avisos a quien llama
	Poll             *pollJSON     `json:"poll,omitempty"`         // solo en la ficha de una encuesta
	MovedTo          *movedJSON    `json:"moved_to,omitempty"`     // a dónde se trasladó, si quien llama lo puede leer
	MovedFrom        *movedJSON    `json:"moved_from,omitempty"`   // de dónde vino, si quien llama lo puede leer
}

type categoryJSON struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"` // general, pregunta, anuncio o encuesta
	Archived    bool   `json:"archived,omitempty"`
}

type discussionIn struct {
	Category    string   `json:"category"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	PollOptions []string `json:"poll_options,omitempty"`
	// PollClosesAt es opcional: AAAA-MM-DD (UTC) o RFC 3339.
	PollClosesAt string `json:"poll_closes_at,omitempty"`
	// PollMultiple deja elegir varias opciones a cada persona.
	PollMultiple bool `json:"poll_multiple,omitempty"`
}

type discussionPatch struct {
	State           *string `json:"state,omitempty"`             // abierta o cerrada
	AnswerCommentID *string `json:"answer_comment_id,omitempty"` // "" quita la respuesta marcada
	StateReason     *string `json:"state_reason,omitempty"`      // al cerrar: resolved, outdated o duplicate
	DuplicateOf     *int    `json:"duplicate_of,omitempty"`      // con duplicate: número de la discusión original
	Title           *string `json:"title,omitempty"`
	Body            *string `json:"body,omitempty"`
	TextVersion     *string `json:"text_version,omitempty"` // la del detalle: title y body solo se escriben si siguen siendo esos
	Category        *string `json:"category,omitempty"`     // slug; solo quien mantiene
	Pinned          *bool   `json:"pinned,omitempty"`       // fijarla arriba de la lista o soltarla; solo quien mantiene
}

type discussionCommentIn struct {
	Body     string `json:"body"`
	ThreadID string `json:"thread_id,omitempty"`
}

func (a *API) registerDiscussionReading() {
	a.handle("GET "+discussionsBase, a.any(a.discussionList))
	a.handle("GET /api/v1/projects/{org}/{project}/discussion-categories", a.any(a.discussionCategories))
	a.handle("GET "+discussionsBase+"/{number}", a.any(a.discussionGet))
	a.handle("POST "+discussionsBase, a.need(a.discussionOpen))
	a.handle("GET "+discussionCommentPath, a.any(a.discussionCommentGet)) // comentarios_leer.go
	a.handle("POST "+discussionsBase+"/{number}/comments", a.need(a.discussionReply))
	a.handle("DELETE "+discussionsBase+"/{number}/comments/{id}", a.need(a.discussionCommentDelete)) // comentarios_borrar.go
	a.handle("PATCH "+discussionsBase+"/{number}", a.need(a.discussionEdit))
}

// discussionAuthorFilter es el nombre de `author`: «yo» es quien llama, y un nombre de antes vale por el de ahora.
func (a *API) discussionAuthorFilter(w http.ResponseWriter, r *http.Request, c caller) (string, bool) {
	name := strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("author")), "@")
	if name != "yo" {
		return antes.Now(r.Context(), a.d.Q, name), true
	}
	if c.actor.IsAnonymous() {
		fail(w, http.StatusBadRequest, "invalid_request", "author=yo pide un token.")
		return "", false
	}
	return c.actor.Handle, true
}

// discussionsIn es lo que piden todas: la capa conectada, el proyecto a la vista y las discusiones encendidas.
func (a *API) discussionsIn(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, conv.Project, bool) {
	if a.com.Com == nil || a.iss.Conv == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return store.Organization{}, store.Project{}, conv.Project{}, false
	}
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return org, p, cp, false
	}
	if !p.DiscussionsOn {
		fail(w, http.StatusNotFound, "not_found", "Este proyecto no tiene discusiones.")
		return org, p, cp, false
	}
	return org, p, cp, true
}

// discussionModerator dice si quien llama ve lo oculto: mantiene el proyecto y su token puede cambiar los ajustes.
func (a *API) discussionModerator(ctx context.Context, c caller, p store.Project) bool {
	if c.actor.IsAnonymous() || c.actor.Kind == "agent" || a.com.Access == nil || !a.can(ctx, c, authz.ProjectSettings, p) {
		return false
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		return false
	}
	_, maintainer := a.com.Access(ctx, u, p)
	return maintainer
}

// discussionOrganizer dice si quien llama puede convertir entre issue y discusión y cambiar la categoría: la persona que
// modera, o el agente que puede cambiar los ajustes (authz ya lo recorta a quien responde por él y al alcance del token). No
// le da nada más de moderar: lo oculto sigue sin verlo.
func (a *API) discussionOrganizer(ctx context.Context, c caller, p store.Project) bool {
	if c.actor.Kind == "agent" {
		return a.can(ctx, c, authz.ProjectSettings, p)
	}
	return a.discussionModerator(ctx, c, p)
}

// discussionOne lee la discusión de la ruta; la oculta, para quien no modera, no existe.
func (a *API) discussionOne(w http.ResponseWriter, r *http.Request, c caller, p store.Project) (store.Discussion, store.DiscussionCategory, bool) {
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		fail(w, http.StatusNotFound, "not_found", "No existe esa discusión.")
		return store.Discussion{}, store.DiscussionCategory{}, false
	}
	d, cat, err := a.com.Com.DiscussionByNumber(r.Context(), p.ID, int32(n))
	if errors.Is(err, community.ErrNotFound) || err == nil && d.Hidden && !a.discussionModerator(r.Context(), c, p) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa discusión.")
		return d, cat, false
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la discusión.")
		return d, cat, false
	}
	return d, cat, true
}

func (a *API) discussionURL(org store.Organization, p store.Project, n int32) string {
	return a.base(org, p) + "/discusiones/" + strconv.Itoa(int(n))
}

func (a *API) discussionAuthor(ctx context.Context, name string, d store.Discussion) assigneeJSON {
	kind := "person"
	if d.AuthorID != nil {
		if u, err := a.d.Q.GetUser(ctx, *d.AuthorID); err == nil {
			kind = kindOf(u.Kind)
		}
	}
	return assigneeJSON{Handle: name, Kind: kind}
}

func (a *API) discussionList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	a.com.Com.SweepInactive(r.Context(), p, a.iss.Conv, cp) // avisa y cierra las que llevan tiempo quietas, antes de listar
	q := r.URL.Query()
	state := q.Get("state")
	if state != "" && state != "abierta" && state != "cerrada" {
		failDetails(w, http.StatusBadRequest, "invalid_request", "state es «abierta» o «cerrada».", campoerr.Dato{Field: "state", Allowed: []string{"abierta", "cerrada"}})
		return
	}
	why := q.Get("state_reason")
	if why != "" && community.CloseReasonLabel(why) == "" {
		failDetails(w, http.StatusBadRequest, "invalid_request", "state_reason es «resolved», «outdated» o «duplicate».", campoerr.Dato{Field: "state_reason", Allowed: []string{community.CloseResolved, community.CloseOutdated, community.CloseDuplicate}})
		return
	}
	answered := ""
	switch q.Get("answered") {
	case "":
	case "true":
		answered = "si"
	case "false":
		answered = "no"
	default:
		failDetails(w, http.StatusBadRequest, "invalid_request", "answered es «true» o «false».", campoerr.Dato{Field: "answered", Allowed: []string{"true", "false"}})
		return
	}
	author, good := a.discussionAuthorFilter(w, r, c)
	if !good {
		return
	}
	order := ""
	switch q.Get("sort") {
	case "", "activity":
	case "votes":
		order = "votos"
	default:
		failDetails(w, http.StatusBadRequest, "invalid_request", "sort es «activity» o «votes».", campoerr.Dato{Field: "sort", Allowed: []string{"activity", "votes"}})
		return
	}
	if utf8.RuneCountInString(q.Get("q")) > maxDiscussionQuery { // como la búsqueda en todos los proyectos
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "q admite hasta "+strconv.Itoa(maxDiscussionQuery)+" caracteres.")
		return
	}
	written, err := codesearch.ParseDiscussionQuery(q.Get("q"))
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", err.Error())
		return
	}
	mod := a.discussionModerator(r.Context(), c, p)
	label := a.discussionLabelFilter(r.Context(), cp, q.Get("label"))
	var rows []store.ListDiscussionsRow
	if written.Qualified { // la caja trae filtros: la misma búsqueda que en todos los proyectos
		if rows, good = a.discussionListFiltered(w, r, c, p, written, codesearch.DiscussionParams{State: state, Answered: answered, Author: author,
			Category: q.Get("category"), Label: label, Reason: why, ByVotes: order == "votos"}); !good {
			return
		}
	} else {
		rows, err = a.d.Q.ListDiscussions(r.Context(), store.ListDiscussionsParams{ProjectID: p.ID, Category: q.Get("category"), State: state,
			ShowHidden: mod, Reason: why, Answered: answered, Author: author, Query: discussionLike.Replace(q.Get("q")), Needle: q.Get("q"), Label: label,
			Sort: order, Limit: maxDiscussionList})
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las discusiones.")
			return
		}
	}
	numbers := make([]int32, len(rows))
	for i, d := range rows {
		numbers[i] = d.Number
	}
	tags, err := a.discussionLabelsOf(r.Context(), cp, numbers...)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las etiquetas.")
		return
	}
	var authors []uuid.UUID
	for _, d := range rows {
		if d.AuthorID != nil && !slices.Contains(authors, *d.AuthorID) {
			authors = append(authors, *d.AuthorID)
		}
	}
	people, err := a.d.Q.UsersByIDs(r.Context(), authors) // todos de una vez, no uno por autor
	if err != nil {
		people = nil // como si no se supiera qué son: se dan por personas
	}
	kinds := make(map[uuid.UUID]string, len(people))
	for _, u := range people {
		kinds[u.ID] = kindOf(u.Kind)
	}
	out := make([]discussionJSON, 0, len(rows))
	for _, d := range rows {
		kind := "person"
		if d.AuthorID != nil && kinds[*d.AuthorID] != "" {
			kind = kinds[*d.AuthorID]
		}
		out = append(out, discussionJSON{Number: int(d.Number), Title: d.Title, Category: d.CategorySlug, State: d.State, Locked: d.Locked,
			Pinned: d.Pinned, Author: assigneeJSON{Handle: d.AuthorName, Kind: kind}, Votes: int(d.Votes), Labels: tags[d.Number], URL: a.discussionURL(org, p, d.Number),
			CreatedAt: d.CreatedAt.Time, LastActivityAt: d.LastActivityAt.Time})
		if d.CategoryKind == community.CatQuestion {
			has := d.Answered
			out[len(out)-1].Answered = &has
		}
		out[len(out)-1].Snippet, _ = issues.VisibleLine(d.Snippet)
		a.closing(r.Context(), &out[len(out)-1], p.ID, d.CloseReason, d.DuplicateOf, mod)
	}
	page, good := paginate(w, r, out, func(d discussionJSON) string { return strconv.Itoa(d.Number) }, seqKey)
	if good {
		ok(w, page)
	}
}

// discussionListFiltered es la lista de un proyecto cuando `q` lleva filtros (codesearch.ParseDiscussionQuery). Como en la
// búsqueda en todos los proyectos, los demás parámetros mandan sobre lo mismo escrito y lo oculto no sale.
func (a *API) discussionListFiltered(w http.ResponseWriter, r *http.Request, c caller, p store.Project, filter codesearch.DiscussionFilter, params codesearch.DiscussionParams) ([]store.ListDiscussionsRow, bool) {
	if a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda no está disponible.")
		return nil, false
	}
	me := ""
	if !c.actor.IsAnonymous() {
		me = c.actor.Handle
		viewer := c.actor.ID
		filter.Viewer = &viewer
	}
	if err := filter.Resolve(r.Context(), a.d.Q, me); err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", err.Error())
		return nil, false
	}
	filter.Apply(params)
	rows, _, err := codesearch.ProjectDiscussions(r.Context(), a.t.SearchDB, p.ID, filter, 0, maxDiscussionList)
	if err != nil {
		a.failTickets(w, r, err)
		return nil, false
	}
	return rows, true
}

func (a *API) discussionCategories(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	cats, err := a.com.Com.Categories(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las categorías.")
		return
	}
	// Las archivadas, solo si se piden y a quien mantiene: las necesita para restaurarlas.
	all := r.URL.Query().Get("archived") == "true" && a.discussionOrganizer(r.Context(), c, p)
	out := []categoryJSON{}
	for _, x := range cats {
		if all || !x.Archived {
			out = append(out, categoryOf(x))
		}
	}
	page, good := paginate(w, r, out, func(x categoryJSON) string { return x.Slug }, seqKey)
	if good {
		ok(w, page)
	}
}

func (a *API) discussionGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	d, cat, good := a.discussionOne(w, r, c, p)
	if !good {
		return
	}
	// La descripción y el hilo se leen como los de un issue: por páginas y apartando la memoria antes.
	talk := issueJSON{Title: d.Title, HiddenText: hiddenLines(d.Title)}
	if r, good = a.issueThread(w, r, conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}, &talk); !good {
		return
	}
	tags, err := a.discussionLabelsOf(r.Context(), cp, d.Number)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las etiquetas.")
		return
	}
	out := discussionJSON{Number: int(d.Number), Title: d.Title, Category: cat.Slug, State: d.State, Locked: d.Locked, Pinned: d.Pinned,
		Labels: tags[d.Number], Author: a.discussionAuthor(r.Context(), d.AuthorName, d), URL: a.discussionURL(org, p, d.Number), CreatedAt: d.CreatedAt.Time,
		LastActivityAt: d.LastActivityAt.Time, TextVersion: talk.TextVersion, Body: talk.Body, HiddenText: talk.HiddenText, Comments: talk.Comments, Thread: talk.Thread,
		ThreadNextCursor: talk.ThreadNextCursor}
	answer, err := a.com.Com.AcceptedAnswer(r.Context(), d)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la respuesta marcada.")
		return
	}
	if answer != nil {
		out.AnswerCommentID = answer.String()
	}
	if cat.Kind == community.CatQuestion {
		has := answer != nil
		out.Answered = &has
	}
	a.closing(r.Context(), &out, p.ID, d.CloseReason, d.DuplicateOf, a.discussionModerator(r.Context(), c, p))
	if err := a.discussionMoves(r.Context(), &out, org, cp, d.Number); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el traslado.")
		return
	}
	if votes, err := a.com.Com.VotesOf(r.Context(), d, nil); err == nil {
		out.Votes = votes.Counts[d.ID]
	}
	if d.Poll {
		var viewer *uuid.UUID
		if !c.actor.IsAnonymous() {
			viewer = &c.actor.ID
		}
		poll, _, err := a.pollData(r.Context(), d, viewer)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la encuesta.")
			return
		}
		out.Poll = &poll
	}
	if !c.actor.IsAnonymous() {
		if st, why, err := a.iss.Conv.WhyNotified(r.Context(), conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}, c.actor.ID); err == nil {
			out.Subscription, out.WhyNotified = st, why
		}
	}
	ok(w, out)
}

func (a *API) discussionOpen(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActDiscussion); !good {
		return
	}
	var in discussionIn
	if !readJSON(w, r, &in) {
		return
	}
	// El texto se mira antes de abrirla: si no, quedaría una discusión sin texto.
	body := strings.TrimSpace(in.Body)
	if body == "" || len(body) > conv.MaxBody {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "La discusión necesita un texto (body), dentro del tamaño de un comentario.", discussionBody)
		return
	}
	if err := conv.CheckText(r.Context(), body); err != nil {
		a.failConv(w, err)
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	sub := conv.Subject{Project: cp, Kind: "discussion"}
	// Antes de abrir la transacción: leer el texto puede salir del proceso.
	opening, err := conv.ReadOpening(r.Context(), a.iss.Conv.PinOpening(r.Context(), sub, body))
	if err != nil {
		a.failConv(w, err)
		return
	}
	d, err := a.com.Com.OpenDiscussion(r.Context(), community.NewDiscussion{Project: p, Author: u, Category: in.Category, Title: in.Title,
		IsMaintainer: a.discussionModerator(r.Context(), c, p), PollOptions: in.PollOptions, PollCloses: in.PollClosesAt, PollMultiple: in.PollMultiple, BodyBytes: len(body), Body: body,
		// El texto entra con la discusión, y quien la abre la sigue.
		InTx: func(ctx context.Context, q *store.Queries, d store.Discussion) error {
			sub.Key = strconv.Itoa(int(d.Number))
			return a.iss.Conv.OpenIn(ctx, q, sub, c.convActor(), opening)
		}})
	if err != nil {
		a.failOpenDiscussion(w, r, c, p, err)
		return
	}
	a.iss.Conv.Announce(r.Context(), sub, c.convActor(), conv.OccurredDiscussionOpened)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(discussionJSON{Number: int(d.Number), Title: d.Title, Category: in.Category, State: d.State,
		Labels: []labelJSON{}, Author: assigneeJSON{Handle: u.Handle, Kind: kindOf(u.Kind)}, URL: a.discussionURL(org, p, d.Number), CreatedAt: d.CreatedAt.Time,
		LastActivityAt: d.LastActivityAt.Time})
}

// failOpenDiscussion dice por qué no se abrió una discusión (también la de una versión, versiones_social.go).
func (a *API) failOpenDiscussion(w http.ResponseWriter, r *http.Request, c caller, p store.Project, err error) {
	switch {
	case failHeld(w, err): // primeras.go
	case failLimit(w, err):
	case errors.Is(err, community.ErrBlocked):
		fail(w, http.StatusForbidden, community.CodeBlockedInProject, blockedMessage)
	case community.GateCode(err) != "":
		a.refuseGate(w, r, c, p, err, community.ActDiscussion)
	case community.IsUser(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
	default:
		slog.Error("api: no se pudo abrir la discusión", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo abrir la discusión.")
	}
}

func (a *API) discussionReply(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	d, _, good := a.discussionOne(w, r, c, p)
	if !good {
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	if d.Locked {
		fail(w, http.StatusForbidden, "locked", "Esta discusión está bloqueada: ya no admite respuestas.")
		return
	}
	var in discussionCommentIn
	if !readJSON(w, r, &in) {
		return
	}
	ci := conv.CommentInput{Body: in.Body}
	if in.ThreadID != "" {
		id, err := uuid.Parse(in.ThreadID)
		if err != nil {
			a.failConv(w, conv.ErrBadThread)
			return
		}
		ci.ThreadID = &id
	}
	sub := conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}
	cm, err := a.iss.Conv.AddComment(a.triageCtx(r, c, p), sub, c.convActor(), ci)
	if errors.Is(err, conv.ErrBadThread) {
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+": thread_id es el id de un comentario directo de esta discusión, no el de uno que ya va en un hilo.", err)
		return
	}
	if err != nil {
		a.failConv(w, err)
		return
	}
	_ = a.d.Q.TouchDiscussion(r.Context(), store.TouchDiscussionParams{ProjectID: p.ID, Number: d.Number})
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(commentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.AuthorName, Kind: kindOf(cm.AuthorKind)}, Body: cm.Body, CreatedAt: cm.CreatedAt.Time,
		URL: a.discussionURL(org, p, d.Number) + "#c-" + cm.ID.String()})
}

// closing pone en out por qué se cerró. La original de un duplicado solo va si quien llama la puede ver.
func (a *API) closing(ctx context.Context, out *discussionJSON, projectID uuid.UUID, reason *string, of *int32, mod bool) {
	if out.State != "cerrada" || reason == nil {
		return
	}
	out.StateReason = *reason
	original, visible, err := a.com.Com.Original(ctx, projectID, of, mod)
	if err != nil {
		slog.WarnContext(ctx, "api: no se pudo leer la discusión original", "número", out.Number, "error", err)
	}
	if visible {
		out.DuplicateOf = int(original.Number)
	}
}

// discussionEdit cierra, reabre, marca la respuesta, cambia el título y el texto (discusiones_editar.go) y la categoría. Son las
// reglas de la web: quien la abrió o quien modera; quien no modera ni hace triaje no reabre ni reescribe una bloqueada ni una que
// cerró otra persona. La categoría la cambia y la fija quien mantiene, persona o agente (discussionOrganizer).
func (a *API) discussionEdit(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	d, cat, good := a.discussionOne(w, r, c, p)
	if !good || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in discussionPatch
	if !readJSON(w, r, &in) {
		return
	}
	text := in.Title != nil || in.Body != nil
	if text || in.Category != nil { // escribir pasa por la puerta de moderación; cerrar, no
		if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
			return
		}
	}
	ctx := r.Context()
	mod := a.discussionModerator(ctx, c, p)
	own := d.AuthorID != nil && *d.AuthorID == c.actor.ID
	organizer := (in.Category != nil || in.Pinned != nil) && a.discussionOrganizer(ctx, c, p)
	// El agente que mantiene ordena la de otro (categoría y fijado), y solo eso.
	onlyOrganize := organizer && in.State == nil && in.AnswerCommentID == nil && !text
	if !mod && !own && !onlyOrganize {
		// El «no» dice lo que sí puede hacer quien contesta preguntas ajenas: comentar.
		msg := "Solo quien la abrió o quien modera."
		switch {
		case in.AnswerCommentID != nil:
			msg += " Deja tu respuesta como comentario (POST …/comments; en MCP, comment; en jh, «jh discusion responder»): la marcan ellos."
		case in.State != nil && *in.State == "cerrada":
			msg += " Si está duplicada o resuelta, dilo en un comentario (MCP comment; «jh discusion responder») y enlaza la otra."
		}
		fail(w, http.StatusForbidden, "forbidden", msg)
		return
	}
	if (in.State == nil || *in.State != "cerrada") && (in.StateReason != nil || in.DuplicateOf != nil) {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "state_reason y duplicate_of van con state «cerrada».", campoerr.Dato{Field: "state_reason", Expected: "solo con state: cerrada"})
		return
	}
	if in.State == nil && in.AnswerCommentID == nil && !text && in.Category == nil && in.Pinned == nil {
		fail(w, http.StatusBadRequest, "invalid_request", "Manda state, answer_comment_id, title, body, category o pinned.")
		return
	}
	if in.Pinned != nil {
		if !organizer {
			fail(w, http.StatusForbidden, "forbidden", "Fijar una discusión es de quien mantiene el proyecto.")
			return
		}
		if *in.Pinned && d.Hidden {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Una discusión oculta no se puede fijar.")
			return
		}
	}
	if in.Category != nil {
		if !organizer {
			fail(w, http.StatusForbidden, "forbidden", "La categoría la cambia quien mantiene el proyecto.")
			return
		}
		if in.AnswerCommentID != nil {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "category no va con answer_comment_id.", campoerr.Dato{Field: "category", Expected: "sin answer_comment_id"})
			return
		}
	}
	if in.State != nil && *in.State != "abierta" && *in.State != "cerrada" {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "state es «abierta» o «cerrada».", campoerr.Dato{Field: "state", Allowed: []string{"abierta", "cerrada"}})
		return
	}
	// La respuesta se comprueba antes de escribir nada.
	var answer *uuid.UUID
	if in.AnswerCommentID != nil {
		if cat.Kind != community.CatQuestion {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "Solo las preguntas tienen respuesta marcada.", campoerr.Dato{Field: "answer_comment_id", Expected: "solo en una pregunta"})
			return
		}
		if *in.AnswerCommentID != "" {
			id, err := uuid.Parse(*in.AnswerCommentID)
			valid := false
			if err == nil {
				if valid, err = a.com.Com.AnswerVisible(ctx, d, id); err != nil {
					fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar la respuesta.")
					return
				}
			}
			if !valid {
				failDetails(w, http.StatusUnprocessableEntity, "invalid", "La respuesta es un comentario directo de esta discusión, a la vista.", campoerr.Dato{Field: "answer_comment_id", Expected: "un comentario directo de esta discusión, a la vista"})
				return
			}
			answer = &id
		}
	}
	// El motivo también se comprueba antes de escribir nada.
	var reason *string
	var original *int32
	if in.State != nil && *in.State == "cerrada" {
		why, of := "", 0
		if in.StateReason != nil {
			why = *in.StateReason
		}
		if in.DuplicateOf != nil {
			of = *in.DuplicateOf
			if why != community.CloseDuplicate {
				failDetails(w, http.StatusUnprocessableEntity, "invalid", "duplicate_of va con state_reason «duplicate».", campoerr.Dato{Field: "duplicate_of", Expected: "solo con state_reason: duplicate"})
				return
			}
		}
		var err error
		if reason, original, err = a.com.Com.CheckCloseReason(ctx, d, why, of, mod); community.IsUser(err) {
			failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
			return
		} else if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar el motivo del cierre.")
			return
		}
	}
	if text && !a.editDiscussionText(w, r, c, org, p, cp, &d, in, mod) {
		return
	}
	if in.Category != nil {
		if cat, good = a.recategorize(w, r, c, org, p, d, *in.Category); !good {
			return
		}
	}
	if in.Pinned != nil && *in.Pinned != d.Pinned {
		if !a.pinDiscussion(w, r, c, org, p, d, *in.Pinned) {
			return
		}
		d.Pinned = *in.Pinned
	}
	if in.State != nil && *in.State != d.State {
		var author *uuid.UUID // la sentencia vuelve a mirar quién la cerró
		if *in.State == "abierta" {
			if d.ConvertedIssue != nil {
				fail(w, http.StatusConflict, "conflict", "Esta discusión se convirtió en un issue: el trabajo sigue allí.")
				return
			}
			if !mod && !a.can(ctx, c, authz.ProjectLand, p) {
				var by uuid.UUID
				if d.ClosedBy != nil {
					by = *d.ClosedBy
				}
				if d.Locked || issues.ClosedByOther(by, c.actor.ID) {
					fail(w, http.StatusForbidden, "locked", "La discusión está bloqueada o la cerró otra persona.")
					return
				}
				author = &c.actor.ID
			}
		}
		if author != nil && *in.State == "abierta" && a.com.Com != nil { // reabrir lo propio ocupa sitio en el tope de abiertas
			u, err := a.d.Q.GetUser(ctx, c.actor.ID)
			if err == nil {
				err = a.com.Com.ReopenRoom(ctx, p, u)
			}
			if err != nil {
				if !failLimit(w, err) {
					fail(w, http.StatusInternalServerError, "server_error", "No se pudo cambiar la discusión.")
				}
				return
			}
		}
		changed, err := a.d.Q.SetDiscussionState(ctx, store.SetDiscussionStateParams{ProjectID: d.ProjectID, Number: d.Number, State: *in.State, By: c.actor.ID, Author: author, Reason: reason, DuplicateOf: original})
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo cambiar la discusión.")
			return
		}
		if changed == 0 && author != nil {
			fail(w, http.StatusForbidden, "locked", "La discusión la cerró otra persona.")
			return
		}
		if !own { // moderar lo de otro queda en la auditoría
			action := "moderation.thread.close"
			if *in.State == "abierta" {
				action = "moderation.thread.reopen"
			}
			a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "discussion", ResourceID: p.ID.String() + ":" + strconv.Itoa(int(d.Number)), IP: c.ip}.By(c.actor))
		}
		if changed > 0 {
			occurred := conv.OccurredDiscussionReopened
			if *in.State == "cerrada" {
				occurred = conv.OccurredDiscussionClosed
			}
			a.iss.Conv.Announce(ctx, conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}, c.convActor(), occurred)
		}
		d.State, d.CloseReason, d.DuplicateOf = *in.State, reason, original
	}
	if in.AnswerCommentID != nil {
		if err := a.d.Q.SetDiscussionAnswer(ctx, store.SetDiscussionAnswerParams{ProjectID: d.ProjectID, Number: d.Number, AnswerCommentID: answer}); err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo marcar la respuesta.")
			return
		}
		if event := community.AnswerEvent(d.AnswerCommentID, answer); event != "" {
			sub := conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}
			var data map[string]any
			if answer != nil {
				data = map[string]any{"comment_id": answer.String()}
			}
			if err := a.iss.Conv.RecordEvent(ctx, sub, c.convActor(), event, data); err != nil {
				slog.WarnContext(ctx, "la respuesta marcada quedó sin entrada en la línea de tiempo", "número", d.Number, "error", err)
			}
			if event == community.EventAnswerMarked && !d.Hidden {
				if err := a.iss.Conv.NotifyAnswerAccepted(ctx, sub, c.convActor(), *answer); err != nil {
					slog.WarnContext(ctx, "no se pudo avisar a quien respondió", "número", d.Number, "error", err)
				}
			}
			if !own || c.actor.Kind == "agent" { // lo de otro y lo que hace un agente quedan en la auditoría
				a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "discussion.answer", ResourceKind: "discussion", ResourceID: p.ID.String() + ":" + strconv.Itoa(int(d.Number)),
					Detail: map[string]any{"marcada": answer != nil}, IP: c.ip}.By(c.actor))
			}
		}
		d.AnswerCommentID = answer
	}
	tags, err := a.discussionLabelsOf(ctx, cp, d.Number)
	if err != nil {
		slog.WarnContext(ctx, "api: no se pudieron leer las etiquetas de la discusión", "número", d.Number, "error", err)
	}
	out := discussionJSON{Number: int(d.Number), Title: d.Title, Category: cat.Slug, State: d.State, Locked: d.Locked, Pinned: d.Pinned,
		Labels: tags[d.Number], Author: a.discussionAuthor(ctx, d.AuthorName, d), URL: a.discussionURL(org, p, d.Number), CreatedAt: d.CreatedAt.Time,
		LastActivityAt: d.LastActivityAt.Time}
	if d.AnswerCommentID != nil {
		out.AnswerCommentID = d.AnswerCommentID.String()
	}
	a.closing(ctx, &out, p.ID, d.CloseReason, d.DuplicateOf, mod)
	ok(w, out)
}

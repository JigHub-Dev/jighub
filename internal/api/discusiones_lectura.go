package api

// Leer y escribir discusiones por la API. Un agente las lee, las abre y comenta como una persona (cuentan en los cupos de quien
// responde por él); votar sigue siendo solo de personas (discusiones.go). Las reglas son las de la web: apagadas no existen,
// una oculta solo la ve quien mantiene y una bloqueada no admite respuestas.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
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

	// Solo en la ficha de una.
	Body             *string       `json:"body,omitempty"`
	HiddenText       bool          `json:"hidden_text,omitempty"`
	AnswerCommentID  string        `json:"answer_comment_id,omitempty"`
	Comments         int           `json:"comments,omitempty"`
	Thread           []commentJSON `json:"thread,omitempty"`
	ThreadNextCursor string        `json:"thread_next_cursor,omitempty"`
	Subscription     string        `json:"subscription,omitempty"` // de quien llama: subscribed o muted
}

type categoryJSON struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"` // general, pregunta o anuncio
}

type discussionIn struct {
	Category    string   `json:"category"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	PollOptions []string `json:"poll_options,omitempty"`
}

type discussionPatch struct {
	State           *string `json:"state,omitempty"`             // abierta o cerrada
	AnswerCommentID *string `json:"answer_comment_id,omitempty"` // "" quita la respuesta marcada
	StateReason     *string `json:"state_reason,omitempty"`      // al cerrar: resolved, outdated o duplicate
	DuplicateOf     *int    `json:"duplicate_of,omitempty"`      // con duplicate: número de la discusión original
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
	a.handle("POST "+discussionsBase+"/{number}/comments", a.need(a.discussionReply))
	a.handle("PATCH "+discussionsBase+"/{number}", a.need(a.discussionEdit))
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
	q := r.URL.Query()
	state := q.Get("state")
	if state != "" && state != "abierta" && state != "cerrada" {
		fail(w, http.StatusBadRequest, "invalid_request", "state es «abierta» o «cerrada».")
		return
	}
	why := q.Get("state_reason")
	if why != "" && community.CloseReasonLabel(why) == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "state_reason es «resolved», «outdated» o «duplicate».")
		return
	}
	mod := a.discussionModerator(r.Context(), c, p)
	rows, err := a.d.Q.ListDiscussions(r.Context(), store.ListDiscussionsParams{ProjectID: p.ID, Category: q.Get("category"), State: state,
		ShowHidden: mod, Reason: why, Query: discussionLike.Replace(q.Get("q")), Label: a.discussionLabelFilter(r.Context(), cp, q.Get("label")),
		Limit: maxDiscussionList})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las discusiones.")
		return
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
	kinds := map[string]string{}
	out := make([]discussionJSON, 0, len(rows))
	for _, d := range rows {
		kind := "person"
		if d.AuthorID != nil {
			k, seen := kinds[d.AuthorName]
			if !seen {
				if u, err := a.d.Q.GetUser(r.Context(), *d.AuthorID); err == nil {
					k = kindOf(u.Kind)
				} else {
					k = "person"
				}
				kinds[d.AuthorName] = k
			}
			kind = k
		}
		out = append(out, discussionJSON{Number: int(d.Number), Title: d.Title, Category: d.CategorySlug, State: d.State, Locked: d.Locked,
			Pinned: d.Pinned, Author: assigneeJSON{Handle: d.AuthorName, Kind: kind}, Votes: int(d.Votes), Labels: tags[d.Number], URL: a.discussionURL(org, p, d.Number),
			CreatedAt: d.CreatedAt.Time, LastActivityAt: d.LastActivityAt.Time})
		a.closing(r.Context(), &out[len(out)-1], p.ID, d.CloseReason, d.DuplicateOf, mod)
	}
	page, good := paginate(w, r, out, func(d discussionJSON) string { return strconv.Itoa(d.Number) }, seqKey)
	if good {
		ok(w, page)
	}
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
	out := []categoryJSON{}
	for _, x := range cats {
		if !x.Archived {
			out = append(out, categoryJSON{Slug: x.Slug, Name: x.Name, Description: x.Description, Kind: x.Kind})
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
	var talk issueJSON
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
		LastActivityAt: d.LastActivityAt.Time, Body: talk.Body, HiddenText: talk.HiddenText, Comments: talk.Comments, Thread: talk.Thread,
		ThreadNextCursor: talk.ThreadNextCursor}
	if d.AnswerCommentID != nil {
		out.AnswerCommentID = d.AnswerCommentID.String()
	}
	a.closing(r.Context(), &out, p.ID, d.CloseReason, d.DuplicateOf, a.discussionModerator(r.Context(), c, p))
	if votes, err := a.com.Com.VotesOf(r.Context(), d, nil); err == nil {
		out.Votes = votes.Counts[d.ID]
	}
	if !c.actor.IsAnonymous() {
		if st, err := a.iss.Conv.SubscriptionOf(r.Context(), conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}, c.actor.ID); err == nil {
			out.Subscription = st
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
		fail(w, http.StatusUnprocessableEntity, "invalid", "La discusión necesita un texto (body), dentro del tamaño de un comentario.")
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
	d, err := a.com.Com.OpenDiscussion(r.Context(), community.NewDiscussion{Project: p, Author: u, Category: in.Category, Title: in.Title,
		IsMaintainer: a.discussionModerator(r.Context(), c, p), PollOptions: in.PollOptions, BodyBytes: len(body)})
	if err != nil {
		a.failOpenDiscussion(w, r, c, p, err)
		return
	}
	sub := conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}
	// Quien la abre la sigue.
	if err := a.iss.Conv.AutoSubscribe(r.Context(), sub, u.ID, conv.ReasonAuthor); err != nil {
		slog.WarnContext(r.Context(), "api: quien abrió la discusión no quedó siguiéndola", "número", d.Number, "error", err)
	}
	if err := a.iss.Conv.SetDescription(conv.Charged(r.Context()), sub, c.convActor(), body); err != nil {
		slog.ErrorContext(r.Context(), "api: la discusión se abrió sin texto", "número", d.Number, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "La discusión "+strconv.Itoa(int(d.Number))+" se abrió, pero su texto no se guardó: no la abras otra vez.")
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(discussionJSON{Number: int(d.Number), Title: d.Title, Category: in.Category, State: d.State,
		Labels: []labelJSON{}, Author: assigneeJSON{Handle: u.Handle, Kind: kindOf(u.Kind)}, URL: a.discussionURL(org, p, d.Number), CreatedAt: d.CreatedAt.Time,
		LastActivityAt: d.LastActivityAt.Time})
}

// failOpenDiscussion dice por qué no se abrió una discusión (también la de una versión, versiones_social.go).
func (a *API) failOpenDiscussion(w http.ResponseWriter, r *http.Request, c caller, p store.Project, err error) {
	switch {
	case failLimit(w, err):
	case errors.Is(err, community.ErrBlocked):
		fail(w, http.StatusForbidden, community.CodeBlockedInProject, blockedMessage)
	case community.GateCode(err) != "":
		a.refuseGate(w, r, c, p, err, community.ActDiscussion)
	case community.IsUser(err):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".")
	default:
		slog.Error("api: no se pudo abrir la discusión", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo abrir la discusión.")
	}
}

func (a *API) discussionReply(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.discussionsIn(w, r, c)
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
	if err != nil {
		a.failConv(w, err)
		return
	}
	_ = a.d.Q.TouchDiscussion(r.Context(), store.TouchDiscussionParams{ProjectID: p.ID, Number: d.Number})
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(commentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.AuthorName, Kind: kindOf(cm.AuthorKind)}, Body: cm.Body, CreatedAt: cm.CreatedAt.Time})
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

// discussionEdit cierra, reabre y marca la respuesta. Son las reglas de la web: quien la abrió o quien modera; quien no modera ni
// hace triaje no reabre una bloqueada ni una que cerró otra persona.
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
	ctx := r.Context()
	mod := a.discussionModerator(ctx, c, p)
	own := d.AuthorID != nil && *d.AuthorID == c.actor.ID
	if !mod && !own {
		fail(w, http.StatusForbidden, "forbidden", "Solo quien la abrió o quien modera.")
		return
	}
	if (in.State == nil || *in.State != "cerrada") && (in.StateReason != nil || in.DuplicateOf != nil) {
		fail(w, http.StatusUnprocessableEntity, "invalid", "state_reason y duplicate_of van con state «cerrada».")
		return
	}
	if in.State == nil && in.AnswerCommentID == nil {
		fail(w, http.StatusBadRequest, "invalid_request", "Manda state o answer_comment_id.")
		return
	}
	if in.State != nil && *in.State != "abierta" && *in.State != "cerrada" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "state es «abierta» o «cerrada».")
		return
	}
	// La respuesta se comprueba antes de escribir nada.
	var answer *uuid.UUID
	if in.AnswerCommentID != nil {
		if cat.Kind != community.CatQuestion {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Solo las preguntas tienen respuesta marcada.")
			return
		}
		if *in.AnswerCommentID != "" {
			id, err := uuid.Parse(*in.AnswerCommentID)
			cm, cerr := a.iss.Conv.Comment(ctx, id)
			if err != nil || cerr != nil || cm.ProjectID != d.ProjectID || cm.SubjectKind != "discussion" || cm.SubjectKey != strconv.Itoa(int(d.Number)) || cm.Role != "comment" || cm.DeletedAt.Valid {
				fail(w, http.StatusUnprocessableEntity, "invalid", "Ese comentario no es de esta discusión.")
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
				fail(w, http.StatusUnprocessableEntity, "invalid", "duplicate_of va con state_reason «duplicate».")
				return
			}
		}
		var err error
		if reason, original, err = a.com.Com.CheckCloseReason(ctx, d, why, of, mod); community.IsUser(err) {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".")
			return
		} else if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar el motivo del cierre.")
			return
		}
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
		d.State, d.CloseReason, d.DuplicateOf = *in.State, reason, original
	}
	if in.AnswerCommentID != nil {
		if err := a.d.Q.SetDiscussionAnswer(ctx, store.SetDiscussionAnswerParams{ProjectID: d.ProjectID, Number: d.Number, AnswerCommentID: answer}); err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo marcar la respuesta.")
			return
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

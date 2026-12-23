package api

// Editar el título y el texto de una discusión, cambiar su categoría, convertirla en issue (y un issue en discusión) y
// corregir un comentario propio. El texto lo cambia quien la abrió o quien modera, con las reglas de los issues. La categoría
// y las conversiones son de una persona que mantiene el proyecto, como en la web: un agente no las hace.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

const discussionCommentPath = discussionsBase + "/{number}/comments/{id}"

var (
	errDiscussionTextLocked = errors.New("La discusión está bloqueada: su texto ya no se cambia.")
	errDiscussionTextClosed = errors.New("La discusión la cerró otra persona: su texto ya no lo cambia quien la abrió.")
)

func (a *API) registerDiscussionEditing() {
	a.handle("POST "+discussionsBase+"/{number}/convert", a.need(a.discussionToIssue))
	a.handle("POST /api/v1/projects/{org}/{project}/issues/{number}/convert", a.need(a.issueToDiscussion))
	a.handle("DELETE /api/v1/projects/{org}/{project}/issues/{number}/convert", a.need(a.undoIssueToDiscussion))
	a.handle("PATCH "+discussionCommentPath, a.need(a.discussionCommentEdit))
	a.registerDiscussionCategories() // discusiones_categorias.go
}

// discussionTextRule es la regla de la web para quien no modera ni hace triaje (free): en una bloqueada no escribe, y quien la
// abrió no reescribe lo que cerró otra persona.
func discussionTextRule(d store.Discussion, user uuid.UUID, free bool) error {
	if free {
		return nil
	}
	if d.Locked {
		return errDiscussionTextLocked
	}
	var by uuid.UUID
	if d.ClosedBy != nil {
		by = *d.ClosedBy
	}
	if d.State == "cerrada" && issues.ClosedByOther(by, user) {
		return errDiscussionTextClosed
	}
	return nil
}

func (a *API) failDiscussionText(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errDiscussionTextLocked), errors.Is(err, errDiscussionTextClosed):
		fail(w, http.StatusForbidden, "locked", err.Error())
	case errors.Is(err, conv.ErrStale):
		failTextChanged(w)
	default:
		a.failConv(w, err)
	}
}

// editDiscussionText cambia el texto y el título. Ya está comprobado que quien llama la abrió o modera. d queda como quedó.
// Devuelve false si ya contestó.
func (a *API) editDiscussionText(w http.ResponseWriter, r *http.Request, c caller, org store.Organization, p store.Project, cp conv.Project, d *store.Discussion, in discussionPatch, mod bool) bool {
	ctx := r.Context()
	free := mod || a.can(ctx, c, authz.ProjectLand, p)
	if err := discussionTextRule(*d, c.actor.ID, free); err != nil {
		a.failDiscussionText(w, err)
		return false
	}
	// Todo se comprueba antes de escribir nada.
	var title, body string
	if in.Title != nil {
		title = strings.TrimSpace(*in.Title)
		if n := utf8.RuneCountInString(title); n < 3 || n > 200 {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "El título necesita entre 3 y 200 caracteres.", campoerr.Dato{Field: "title", Min: 3, Max: 200})
			return false
		}
	}
	if in.Body != nil {
		body = strings.TrimSpace(*in.Body)
		if body == "" || len(body) > conv.MaxBody {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "La discusión necesita un texto (body), dentro del tamaño de un comentario.", discussionBody)
			return false
		}
		if err := conv.CheckText(ctx, body); err != nil {
			a.failConv(w, err)
			return false
		}
	}
	sub := conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}
	var seenBody *string
	seenTitle := d.Title
	if in.TextVersion != nil {
		was, good := sameText(w, r, a.iss.Conv, sub, d.Title, *in.TextVersion)
		if !good {
			return false
		}
		seenBody = &was
	}
	actor := c.convActor()
	number := d.Number
	// La regla se vuelve a mirar, con la fila bloqueada, en la transacción que escribe.
	locked := func(ctx context.Context, q store.Querier) (store.Discussion, error) {
		now, err := q.LockDiscussion(ctx, store.LockDiscussionParams{ProjectID: p.ID, Number: number})
		if err != nil {
			return now, err
		}
		return now, discussionTextRule(now, c.actor.ID, free)
	}
	var fields []string
	// El texto antes que el título: si no entra (cupo, ya es otro), tampoco cambia el título.
	if in.Body != nil {
		bctx := conv.WithGuard(a.triageCtx(r, c, p), func(ctx context.Context, q store.Querier) error {
			_, err := locked(ctx, q)
			return err
		})
		if seenBody != nil {
			bctx = conv.WithSeenText(bctx, *seenBody)
		}
		if err := a.iss.Conv.SetDescription(bctx, sub, actor, body); err != nil {
			a.failDiscussionText(w, err)
			return false
		}
		fields = append(fields, "texto")
	}
	if in.Title != nil && title != d.Title {
		err := a.iss.Conv.WriteCharged(ctx, actor, p.ID, conv.WriteComment, len(title), func(ctx context.Context, q *store.Queries) error {
			now, err := locked(ctx, q)
			if err != nil {
				return err
			}
			if in.TextVersion != nil && now.Title != seenTitle {
				return conv.ErrStale
			}
			return q.SetDiscussionTitle(ctx, store.SetDiscussionTitleParams{ProjectID: p.ID, Number: number, Title: title})
		})
		if err != nil {
			a.failDiscussionText(w, err)
			return false
		}
		d.Title = title
		fields = append(fields, "título")
	}
	if len(fields) == 0 {
		return true
	}
	action := "discussion.edit"
	if d.AuthorID == nil || *d.AuthorID != c.actor.ID { // moderar lo de otro
		action = "moderation.discussion.edit"
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "discussion", ResourceID: p.ID.String() + ":" + strconv.Itoa(int(number)),
		IP: c.ip, Detail: map[string]any{"campos": fields}}.By(c.actor))
	return true
}

// recategorize pasa la discusión a la categoría slug. Ya está comprobado que quien llama mantiene (discussionOrganizer). Devuelve false si ya contestó.
func (a *API) recategorize(w http.ResponseWriter, r *http.Request, c caller, org store.Organization, p store.Project, d store.Discussion, slug string) (store.DiscussionCategory, bool) {
	ctx := r.Context()
	// Un anuncio lo abre quien mantiene: se mira quién la abrió, con la misma regla que la web.
	authorMaintains := false
	if d.AuthorID != nil && a.com.Access != nil {
		if u, err := a.d.Q.GetUser(ctx, *d.AuthorID); err == nil && u.Kind != "agent" {
			_, maintainer := a.com.Access(ctx, u, p)
			authorMaintains = maintainer
		}
	}
	from, to, err := a.com.Com.ChangeCategory(ctx, p.ID, d.Number, slug, authorMaintains)
	switch {
	case errors.Is(err, community.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe esa discusión.")
		return to, false
	case community.IsUser(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
		return to, false
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo cambiar la categoría.")
		return to, false
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.discussion.category", ResourceKind: "discussion", ResourceID: p.ID.String() + ":" + strconv.Itoa(int(d.Number)),
		IP: c.ip, Detail: map[string]any{"de": from.Slug, "a": to.Slug}}.By(c.actor))
	return to, true
}

type discussionConvertIn struct {
	Title string `json:"title,omitempty"` // del issue; hace falta si la discusión está oculta
}

type discussionConverted struct {
	Number int    `json:"number"` // del issue
	URL    string `json:"url"`
}

type issueConvertIn struct {
	Category string `json:"category"` // slug
}

// converter es lo que piden las dos conversiones: discusiones encendidas, poder comentar y mantener (discussionOrganizer).
func (a *API) converter(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, conv.Project, bool) {
	org, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return org, p, cp, false
	}
	if a.iss.Issues == nil || a.iss.Labels == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Los issues no están disponibles.")
		return org, p, cp, false
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return org, p, cp, false
	}
	if !a.discussionOrganizer(r.Context(), c, p) {
		fail(w, http.StatusForbidden, "forbidden", "Convertir lo hace quien mantiene el proyecto: si hace falta, pídeselo en un comentario.")
		return org, p, cp, false
	}
	return org, p, cp, true
}

// discussionToIssue es «Convertir en issue» de la web: abre el issue con el texto y las etiquetas, enlaza y cierra la discusión.
func (a *API) discussionToIssue(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.converter(w, r, c)
	if !good {
		return
	}
	if p.IssuesOff {
		fail(w, http.StatusNotFound, "section_off", "Este proyecto tiene apagados los issues.")
		return
	}
	d, cat, good := a.discussionOne(w, r, c, p)
	if !good {
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	var in discussionConvertIn
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	base := "/" + org.Slug + "/" + p.Slug
	key := strconv.Itoa(int(d.Number))
	sub, actor := conv.Subject{Project: cp, Kind: "discussion", Key: key}, c.convActor()
	// El issue nacería sin el bloqueo que alguien puso en la discusión: convertirla la abriría.
	if !c.actor.IsHuman() {
		lock, err := a.iss.Conv.LockOf(ctx, sub)
		if err != nil {
			a.failConv(w, err)
			return
		}
		if d.Locked || lock != nil {
			fail(w, http.StatusForbidden, "locked", "La discusión está bloqueada y el issue saldría sin bloqueo: la convierte una persona.")
			return
		}
	}
	n, err := a.com.Com.ConvertToIssue(ctx, p.ID, d.Number, func(ctx context.Context, d store.Discussion, claim func(context.Context, store.Querier, int32) error) (int32, error) {
		src, err := a.com.Com.IssueText(ctx, d)
		if err != nil {
			return 0, err
		}
		title, err := src.IssueTitle(in.Title)
		if err != nil {
			return 0, err
		}
		body := src.Body
		note := fmt.Sprintf("Convertida desde la [discusión %d](%s) de %s, abierta por %s.", d.Number, base+"/discusiones/"+key, cat.Name, src.AuthorName)
		if body != "" {
			body += conv.CopySeparator
		}
		// Las etiquetas puestas que siguen valiendo en el proyecto.
		applied, err := a.iss.Labels.ForSubjects(ctx, cp, "discussion", []string{key})
		if err != nil {
			return 0, err
		}
		var labelIDs []uuid.UUID
		if len(applied[key]) > 0 {
			all, err := a.iss.Labels.Effective(ctx, cp)
			if err != nil {
				return 0, err
			}
			usable := map[uuid.UUID]bool{}
			for _, l := range all {
				usable[l.ID] = true
			}
			for _, l := range applied[key] {
				if usable[l.ID] {
					labelIDs = append(labelIDs, l.ID)
				}
			}
		}
		is, err := a.iss.Issues.Create(ctx, cp, actor, issues.CreateInput{Title: title, Body: body + note, LabelIDs: labelIDs,
			Lock: a.com.Com.LockForIssue(p.ID, d.Number, src),
			InTx: func(ctx context.Context, q store.Querier, n int) error {
				if err := community.CopyLabels(ctx, q, p.ID, "discussion", d.Number, "issue", int32(n), actor.Name); err != nil {
					return err
				}
				return claim(ctx, q, int32(n))
			}})
		if err != nil {
			return 0, err
		}
		return int32(is.Number), nil
	})
	switch {
	case failLimit(w, err):
		return
	case errors.Is(err, community.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe esa discusión.")
		return
	case community.IsUser(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
		return
	case err != nil:
		a.failIssue(w, err)
		return
	}
	// El enlace va fuera de la transacción del issue y ya no se puede reintentar la conversión: se termina aunque quien la
	// pidió se haya ido.
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := a.iss.Conv.AddLink(after, sub, actor, "relates", "#"+strconv.Itoa(int(n))); err != nil {
		slog.WarnContext(ctx, "api: la discusión convertida quedó sin el enlace", "número", d.Number, "error", err)
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.discussion.to_issue", ResourceKind: "discussion", ResourceID: p.ID.String() + ":" + key,
		IP: c.ip, Detail: map[string]any{"issue": n}}.By(c.actor))
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(discussionConverted{Number: int(n), URL: a.base(org, p) + "/issues/" + strconv.Itoa(int(n))})
}

// issueToDiscussion es «Convertir en discusión» de la web: abre la discusión con el texto del issue y lo cierra.
func (a *API) issueToDiscussion(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.converter(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	i, err := a.iss.Issues.Get(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActDiscussion); !good {
		return
	}
	var in issueConvertIn
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	if _, err := a.com.Com.Categories(ctx, p.ID); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las categorías.")
		return
	}
	number, actor := int32(i.Number), c.convActor()
	src, err := a.com.Com.IssueSource(ctx, nil, p.ID, number)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	body := src.Body
	if body != "" {
		body += conv.CopySeparator
	}
	body += fmt.Sprintf("Convertida desde el [issue #%d](%s), abierto por %s. Los comentarios anteriores siguen allí.",
		i.Number, "/"+org.Slug+"/"+p.Slug+"/issues/"+strconv.Itoa(i.Number), src.AuthorName)
	opening, err := conv.ReadOpening(ctx, body)
	if err != nil {
		a.failConv(w, err)
		return
	}
	lock, err := a.iss.Conv.LockOf(ctx, issues.Subject(cp, i.Number))
	if err != nil {
		a.failConv(w, err)
		return
	}
	var out store.Discussion
	_, err = a.iss.Issues.ToDiscussion(ctx, cp, i.Number, actor, func(ctx context.Context, q *store.Queries, row store.Issue) (int32, error) {
		d, err := a.com.Com.OpenFromIssue(ctx, q, community.FromIssue{Project: p, Author: u, Category: in.Category, Number: number,
			Want: src, Locked: row.Locked || lock != nil, BodyBytes: len(body)})
		if err != nil {
			return 0, err
		}
		out = d
		if d.FromIssueUndone { // reusada: ya tiene su texto
			return d.Number, nil
		}
		return d.Number, a.iss.Conv.OpenCopyIn(ctx, q, conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}, actor, opening)
	})
	switch {
	case failLimit(w, err):
		return
	case errors.Is(err, issues.ErrConverted), errors.Is(err, issues.ErrFromDiscussion), errors.Is(err, issues.ErrTransferred):
		failConflict(w, "conflict", err)
		return
	case community.IsUser(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
		return
	case err != nil:
		a.failIssue(w, err)
		return
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.issue.to_discussion", ResourceKind: "issue", ResourceID: org.Slug + "/" + p.Slug + "#" + strconv.Itoa(i.Number),
		IP: c.ip, Detail: map[string]any{"discusion": out.Number}}.By(c.actor))
	a.iss.Conv.NoticeDiscussionTopics(ctx, conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(out.Number))}, actor) // nueva en su categoría
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(discussionJSON{Number: int(out.Number), Title: out.Title, Category: in.Category, State: out.State, Locked: out.Locked,
		Labels: []labelJSON{}, Author: assigneeJSON{Handle: u.Handle, Kind: kindOf(u.Kind)}, URL: a.discussionURL(org, p, out.Number), CreatedAt: out.CreatedAt.Time,
		LastActivityAt: out.LastActivityAt.Time})
}

// discussionCommentEdit corrige un comentario propio (comentarios_editar.go).
func (a *API) discussionCommentEdit(w http.ResponseWriter, r *http.Request, c caller) {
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
	if d.Locked && !a.discussionModerator(r.Context(), c, p) && !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.failDiscussionText(w, errDiscussionTextLocked)
		return
	}
	a.editOwnComment(w, r.WithContext(a.triageCtx(r, c, p)), c, a.iss.Conv, p, conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}, a.failConv)
}

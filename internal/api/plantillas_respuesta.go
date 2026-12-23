package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/replies"
	"jighub/internal/store"
)

// Plantillas de respuesta del proyecto y de su organización (docs/ISSUES.md, «Plantillas de respuesta»). Leerlas pide ser del
// proyecto o de la organización; escribir las del proyecto, `project.settings`. Las de la organización las escribe un dueño en la web.
//
//	GET    /api/v1/projects/{org}/{project}/reply-templates        las que ve quien llama, con las variables puestas en `text`
//	POST   /api/v1/projects/{org}/{project}/reply-templates        crea una del proyecto
//	PATCH  /api/v1/projects/{org}/{project}/reply-templates/{id}   cambia title y/o body
//	DELETE /api/v1/projects/{org}/{project}/reply-templates/{id}   la borra

func (a *API) registerReplyTemplates() {
	const base = "/api/v1/projects/{org}/{project}/reply-templates"
	a.handle("GET "+base, a.need(a.replyTemplateList))
	a.handle("POST "+base, a.need(a.replyTemplateCreate))
	a.handle("PATCH "+base+"/{id}", a.need(a.replyTemplatePatch))
	a.handle("DELETE "+base+"/{id}", a.need(a.replyTemplateDelete))
}

type replyTemplateJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// Scope es «project» o «organization».
	Scope string `json:"scope"`
	// Text es body con las variables que se conocen ya puestas.
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url,omitempty"` // la página web; va al crearlo
}

func replyTemplateView(x replies.Shared, v replies.Vars) replyTemplateJSON {
	scope := "organization"
	if x.Project {
		scope = "project"
	}
	return replyTemplateJSON{ID: x.ID.String(), Title: x.Title, Body: x.Body, Scope: scope, Text: replies.Fill(x.Body, v),
		CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt}
}

func failReplyTemplate(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, replies.ErrSharedNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, replies.ErrSharedTaken), errors.Is(err, replies.ErrSharedLimit):
		failConflict(w, "conflict", err)
	case errors.Is(err, replies.ErrTitle), errors.Is(err, replies.ErrBody):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) replyTemplateList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	list, err := replies.New(a.d.Q).Visible(r.Context(), a.d.Authz, c.actor, p)
	if err != nil {
		failReplyTemplate(w, err)
		return
	}
	q := r.URL.Query()
	v := replies.Vars{Author: q.Get("author"), Me: c.actor.Handle, Project: org.Slug + "/" + p.Slug}
	if n, err := strconv.ParseUint(q.Get("number"), 10, 32); err == nil && n > 0 {
		v.Number = strconv.FormatUint(n, 10)
	}
	out := make([]replyTemplateJSON, 0, len(list))
	for _, x := range list {
		out = append(out, replyTemplateView(x, v))
	}
	if pg, good := paginate(w, r, out, func(x replyTemplateJSON) string { return x.ID }, seqKey); good {
		ok(w, pg)
	}
}

// replyTemplateScope resuelve el proyecto de la ruta y comprueba que quien llama puede escribir sus plantillas.
func (a *API) replyTemplateScope(w http.ResponseWriter, r *http.Request, c caller) (store.Project, replies.Scope, bool) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return p, replies.Scope{}, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.Slug)
		return p, replies.Scope{}, false
	}
	return p, replies.Scope{Org: p.OrgID, Project: &p.ID}, true
}

func (a *API) replyTemplateCreate(w http.ResponseWriter, r *http.Request, c caller) {
	p, sc, good := a.replyTemplateScope(w, r, c)
	if !good {
		return
	}
	var in savedReplyIn
	if !readStrict(w, r, &in) {
		return
	}
	x, err := replies.New(a.d.Q).CreateShared(r.Context(), sc, deref(in.Title), deref(in.Body))
	if err != nil {
		failReplyTemplate(w, err)
		return
	}
	a.auditProject(r, c, p, audit.ReplyTemplateCreated, "reply_template", x.ID.String())
	view := replyTemplateView(x, replies.Vars{})
	view.URL = a.projectBase(r.PathValue("org"), p.Slug) + "/ajustes/plantillas-de-respuesta"
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(view)
}

func (a *API) replyTemplatePatch(w http.ResponseWriter, r *http.Request, c caller) {
	p, sc, good := a.replyTemplateScope(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failReplyTemplate(w, replies.ErrSharedNotFound)
		return
	}
	var in savedReplyIn
	if !readStrict(w, r, &in) {
		return
	}
	svc := replies.New(a.d.Q)
	cur, err := svc.GetShared(r.Context(), sc, id)
	if err != nil {
		failReplyTemplate(w, err)
		return
	}
	title, body := cur.Title, cur.Body
	if in.Title != nil {
		title = *in.Title
	}
	if in.Body != nil {
		body = *in.Body
	}
	x, err := svc.UpdateShared(r.Context(), sc, id, title, body)
	if err != nil {
		failReplyTemplate(w, err)
		return
	}
	a.auditProject(r, c, p, audit.ReplyTemplateChanged, "reply_template", x.ID.String())
	ok(w, replyTemplateView(x, replies.Vars{}))
}

func (a *API) replyTemplateDelete(w http.ResponseWriter, r *http.Request, c caller) {
	p, sc, good := a.replyTemplateScope(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failReplyTemplate(w, replies.ErrSharedNotFound)
		return
	}
	if err := replies.New(a.d.Q).DeleteShared(r.Context(), a.iss.Conv.Pool(), c.actor, sc, id); err != nil {
		failReplyTemplate(w, err)
		return
	}
	a.auditProject(r, c, p, audit.ReplyTemplateDeleted, "reply_template", id.String())
	w.WriteHeader(http.StatusNoContent)
}

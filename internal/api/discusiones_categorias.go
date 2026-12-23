package api

// Las categorías de discusión de un proyecto: crear, editar, ordenar, archivar y borrar. Las reglas son las de la web
// (internal/community) y las lleva quien mantiene el proyecto, persona o agente (discussionOrganizer).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/store"
)

const categoriesBase = "/api/v1/projects/{org}/{project}/discussion-categories"

type categoryIn struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind"` // general, pregunta, anuncio o encuesta
}

// categoryPatch lleva un cambio por petición: el texto (name, description), archived o move.
type categoryPatch struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Archived    *bool   `json:"archived,omitempty"`
	Move        string  `json:"move,omitempty"` // up | down
}

func (a *API) registerDiscussionCategories() {
	a.handle("POST "+categoriesBase, a.need(a.categoryCreate))
	a.handle("PATCH "+categoriesBase+"/{slug}", a.need(a.categoryEdit))
	a.handle("DELETE "+categoriesBase+"/{slug}", a.need(a.categoryDelete))
}

// categoryGate es lo que piden las tres: discusiones encendidas y mantener el proyecto.
func (a *API) categoryGate(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, _, good := a.discussionsIn(w, r, c)
	if !good {
		return org, p, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return org, p, false
	}
	if !a.discussionOrganizer(r.Context(), c, p) {
		fail(w, http.StatusForbidden, "forbidden", "Las categorías son de quien mantiene el proyecto.")
		return org, p, false
	}
	return org, p, true
}

func (a *API) failCategory(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, community.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe esa categoría.")
	case community.IsUser(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo cambiar la categoría.")
	}
}

func (a *API) auditCategory(ctx context.Context, c caller, org store.Organization, p store.Project, slug string) {
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: "project.discussion.category", ResourceKind: "project", ResourceID: p.ID.String(),
		IP: c.ip, Detail: map[string]any{"categoria": slug}}.By(c.actor))
}

func categoryOf(x store.DiscussionCategory) categoryJSON {
	return categoryJSON{Slug: x.Slug, Name: x.Name, Description: x.Description, Kind: x.Kind, Archived: x.Archived}
}

// category lee una categoría del proyecto, también si está archivada.
func (a *API) category(ctx context.Context, p store.Project, slug string) (store.DiscussionCategory, error) {
	cats, err := a.com.Com.Categories(ctx, p.ID)
	if err != nil {
		return store.DiscussionCategory{}, err
	}
	for _, x := range cats {
		if x.Slug == slug {
			return x, nil
		}
	}
	return store.DiscussionCategory{}, community.ErrNotFound
}

func (a *API) categoryCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.categoryGate(w, r, c)
	if !good {
		return
	}
	var in categoryIn
	if !readJSON(w, r, &in) {
		return
	}
	x, err := a.com.Com.CreateCategory(r.Context(), p.ID, in.Name, in.Description, in.Kind)
	if err != nil {
		a.failCategory(w, err)
		return
	}
	a.auditCategory(r.Context(), c, org, p, x.Slug)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(categoryOf(x))
}

func (a *API) categoryEdit(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.categoryGate(w, r, c)
	if !good {
		return
	}
	var in categoryPatch
	if !readJSON(w, r, &in) {
		return
	}
	text := in.Name != nil || in.Description != nil
	changes := 0
	for _, asked := range []bool{text, in.Archived != nil, in.Move != ""} {
		if asked {
			changes++
		}
	}
	if changes != 1 || in.Move != "" && in.Move != "up" && in.Move != "down" {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Manda un solo cambio: name o description, archived, o move (up o down).", campoerr.Dato{Field: "move", Expected: "un solo cambio: name o description, archived, o move", Allowed: []string{"up", "down"}})
		return
	}
	ctx, slug := r.Context(), r.PathValue("slug")
	cur, err := a.category(ctx, p, slug)
	if err != nil {
		a.failCategory(w, err)
		return
	}
	switch {
	case text:
		name, help := cur.Name, cur.Description
		if in.Name != nil {
			name = *in.Name
		}
		if in.Description != nil {
			help = *in.Description
		}
		err = a.com.Com.RenameCategory(ctx, p.ID, slug, name, help)
	case in.Archived != nil:
		err = a.com.Com.ArchiveCategory(ctx, p.ID, slug, *in.Archived)
	case in.Move == "up":
		err = a.com.Com.MoveCategory(ctx, p.ID, slug, -1)
	default:
		err = a.com.Com.MoveCategory(ctx, p.ID, slug, 1)
	}
	if err != nil {
		a.failCategory(w, err)
		return
	}
	a.auditCategory(ctx, c, org, p, slug)
	if cur, err = a.category(ctx, p, slug); err != nil {
		a.failCategory(w, err)
		return
	}
	ok(w, categoryOf(cur))
}

func (a *API) categoryDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.categoryGate(w, r, c)
	if !good {
		return
	}
	slug := r.PathValue("slug")
	if err := a.com.Com.DeleteCategory(r.Context(), p.ID, c.actor, slug); err != nil {
		a.failCategory(w, err)
		return
	}
	a.auditCategory(r.Context(), c, org, p, slug)
	w.WriteHeader(http.StatusNoContent)
}

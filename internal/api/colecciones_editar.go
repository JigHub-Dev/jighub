package api

// Curar colecciones por la API, con las reglas de la web (web/colecciones.go): las de una organización las cura un dueño, con
// el permiso org.collections. Las de la instalación son de su administración y se curan solo en la web.
//
//	POST          /api/v1/collections
//	PATCH|DELETE  /api/v1/collections/{slug}

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
)

const collectionsInWeb = "Las colecciones de la instalación las cura su administración en la web."

type collectionNewIn struct {
	Org         string   `json:"org"`
	Slug        string   `json:"slug,omitempty"` // sin ella sale del título
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Projects    []string `json:"projects,omitempty"` // organización/proyecto, públicos y listados, en orden
}

type collectionEditIn struct {
	Title          *string   `json:"title,omitempty"`
	Description    *string   `json:"description,omitempty"`
	Projects       *[]string `json:"projects,omitempty"` // reemplaza la lista
	AddProjects    []string  `json:"add_projects,omitempty"`
	RemoveProjects []string  `json:"remove_projects,omitempty"`
}

func (a *API) registerCollectionWrites() {
	a.handle("POST /api/v1/collections", a.need(a.collectionCreate))
	a.handle("PATCH /api/v1/collections/{slug}", a.need(a.collectionPatch))
	a.handle("DELETE /api/v1/collections/{slug}", a.need(a.collectionDelete))
}

// curates dice si quien llama cura esa colección.
func (a *API) curates(ctx context.Context, c caller, col community.Collection) bool {
	return col.OrgID != nil && !c.actor.IsAnonymous() && a.d.Authz.Can(ctx, c.actor, authz.OrgCollections, authz.OrgRes(*col.OrgID))
}

// curated lee la colección de la ruta para quien la cura. La que no se ve no se delata con un 403.
func (a *API) curated(w http.ResponseWriter, r *http.Request, c caller) (*community.Service, community.Collection, bool) {
	com, good := a.community(w)
	if !good {
		return nil, community.Collection{}, false
	}
	col, err := com.CollectionBySlug(r.Context(), r.PathValue("slug"))
	curates, shown := false, false
	if err == nil {
		if curates = a.curates(r.Context(), c, col); !curates {
			shown, err = a.collectionPublic(r.Context(), com, c, col)
		}
	}
	if errors.Is(err, community.ErrNotFound) || err == nil && !curates && !shown {
		fail(w, http.StatusNotFound, "not_found", "No existe esa colección.")
		return nil, col, false
	}
	if err != nil {
		a.failCommunity(w, err)
		return nil, col, false
	}
	if !curates {
		if col.OrgID == nil {
			fail(w, http.StatusForbidden, "web_only", collectionsInWeb)
		} else {
			a.deny(w, r, c, authz.OrgCollections, "org", col.OrgSlug)
		}
		return nil, col, false
	}
	return com, col, true
}

// collectionFull es la ficha para quien la cura: además, todo lo guardado, se muestre o no.
func (a *API) collectionFull(w http.ResponseWriter, r *http.Request, com *community.Service, slug string, status int) {
	ctx := r.Context()
	col, err := com.CollectionBySlug(ctx, slug)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := a.collectionBody(col)
	if out.AllProjects, err = com.CollectionRefs(ctx, col.ID); err != nil {
		a.failCommunity(w, err)
		return
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}

func (a *API) auditCollection(r *http.Request, c caller, org uuid.UUID, action, slug string) {
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org, Action: action, ResourceKind: "collection", ResourceID: slug, IP: c.ip}.By(c.actor))
}

func (a *API) collectionCreate(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	var in collectionNewIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Org == "" {
		fail(w, http.StatusForbidden, "web_only", collectionsInWeb)
		return
	}
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, in.Org)
	can := err == nil && a.d.Authz.Can(ctx, c.actor, authz.OrgCollections, authz.OrgRes(org.ID))
	if !can {
		shown := false
		if err == nil {
			shown, err = com.OrgShown(ctx, c.actor, org.ID)
		}
		if err != nil || !shown {
			fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
			return
		}
		a.deny(w, r, c, authz.OrgCollections, "org", org.Slug)
		return
	}
	col, err := com.SaveCollection(ctx, community.Collection{Slug: in.Slug, Title: in.Title, Description: in.Description, OrgID: &org.ID}, in.Projects, c.actor.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	a.auditCollection(r, c, org.ID, audit.CollectionCreated, col.Slug)
	a.collectionFull(w, r, com, col.Slug, http.StatusCreated)
}

// editRefs aplica lo que se pone y se quita a la lista, sin distinguir mayúsculas.
func editRefs(refs, add, remove []string) []string {
	same := func(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }
	out := slices.DeleteFunc(slices.Clone(refs), func(x string) bool {
		return slices.ContainsFunc(remove, func(y string) bool { return same(x, y) })
	})
	for _, n := range add {
		if !slices.ContainsFunc(out, func(x string) bool { return same(x, n) }) {
			out = append(out, n)
		}
	}
	return out
}

func (a *API) collectionPatch(w http.ResponseWriter, r *http.Request, c caller) {
	com, col, good := a.curated(w, r, c)
	if !good {
		return
	}
	var in collectionEditIn
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	var refs []string
	if in.Projects != nil {
		refs = *in.Projects
	} else {
		var err error
		if refs, err = com.CollectionRefs(ctx, col.ID); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	if in.Title != nil {
		col.Title = *in.Title
	}
	if in.Description != nil {
		col.Description = *in.Description
	}
	if _, err := com.SaveCollection(ctx, col, editRefs(refs, in.AddProjects, in.RemoveProjects), c.actor.ID); err != nil {
		a.failCommunity(w, err)
		return
	}
	a.auditCollection(r, c, *col.OrgID, audit.CollectionUpdated, col.Slug)
	a.collectionFull(w, r, com, col.Slug, http.StatusOK)
}

func (a *API) collectionDelete(w http.ResponseWriter, r *http.Request, c caller) {
	com, col, good := a.curated(w, r, c)
	if !good {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Borrar una colección no se deshace y lo hace una persona. Un agente puede cambiarla o pedírselo a quien responde por él.")
		return
	}
	if err := com.DeleteCollection(r.Context(), col.ID); err != nil {
		a.failCommunity(w, err)
		return
	}
	a.auditCollection(r, c, *col.OrgID, audit.CollectionDeleted, col.Slug)
	w.WriteHeader(http.StatusNoContent)
}

func init() {
	docs["POST /api/v1/collections"] = opDoc{Tag: tCommunity, Summary: "Crear una colección", Perm: authz.OrgCollections, Body: collectionNewIn{}, Resp: collectionJSON{}, Status: 201,
		Desc: "De una organización pública, por un dueño. Los proyectos son `organización/proyecto`, públicos y listados. Las de la instalación se curan en la web (403 `web_only`)."}
	docs["PATCH /api/v1/collections/{slug}"] = opDoc{Tag: tCommunity, Summary: "Cambiar una colección", Perm: authz.OrgCollections, Body: collectionEditIn{}, Resp: collectionJSON{},
		Desc: "Lo que no se manda se queda. `projects` reemplaza la lista; `add_projects` y `remove_projects` ponen y quitan. La dirección y el dueño no cambian."}
	docs["DELETE /api/v1/collections/{slug}"] = opDoc{Tag: tCommunity, Summary: "Borrar una colección", Perm: authz.OrgCollections, NoContent: true,
		Desc: "Borra la lista, no sus proyectos. No se deshace: lo hace una persona (un agente, 403 `people_only`)."}
}

package api

// Colecciones curadas, para descubrir por la API. Solo las que hoy enseñan algún proyecto público, como en la web.

import (
	"context"
	"errors"
	"net/http"

	"jighub/internal/community"
)

type collectionJSON struct {
	Slug        string               `json:"slug"`
	Title       string               `json:"title"`
	Description string               `json:"description"`
	Org         string               `json:"org"` // vacío si es de la instalación
	Projects    int                  `json:"projects"`
	URL         string               `json:"url"`
	Items       []exploreProjectJSON `json:"items,omitempty"`
	// AllProjects es todo lo guardado, se muestre o no: solo para quien la cura.
	AllProjects []string `json:"all_projects,omitempty"`
}

func (a *API) registerCollections() {
	a.handle("GET /api/v1/collections", a.any(a.collectionList))
	a.handle("GET /api/v1/collections/{slug}", a.any(a.collectionGet))
}

// collectionPublic: con algún proyecto que mostrar y, si es de una organización, con esta a la vista de quien llama.
func (a *API) collectionPublic(ctx context.Context, com *community.Service, c caller, col community.Collection) (bool, error) {
	if col.N == 0 {
		return false, nil
	}
	if col.OrgID == nil {
		return true, nil
	}
	return com.OrgShown(ctx, c.actor, *col.OrgID)
}

func (a *API) collectionBody(col community.Collection) collectionJSON {
	return collectionJSON{Slug: col.Slug, Title: col.Title, Description: col.Description, Org: col.OrgSlug, Projects: col.N,
		URL: a.webURL("/colecciones/" + col.Slug)}
}

func (a *API) collectionList(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	all, err := com.Collections(r.Context())
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := make([]collectionJSON, 0, len(all))
	for _, col := range all {
		shown, err := a.collectionPublic(r.Context(), com, c, col)
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		if shown || a.curates(r.Context(), c, col) {
			out = append(out, a.collectionBody(col))
		}
	}
	if page, good := paginate(w, r, out, func(x collectionJSON) string { return x.Slug }, seqKey); good {
		ok(w, page)
	}
}

func (a *API) collectionGet(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	col, err := com.CollectionBySlug(r.Context(), r.PathValue("slug"))
	shown, curates := false, false
	if err == nil {
		if curates = a.curates(r.Context(), c, col); curates {
			shown = true
		} else {
			shown, err = a.collectionPublic(r.Context(), com, c, col)
		}
	}
	if errors.Is(err, community.ErrNotFound) || err == nil && !shown {
		fail(w, http.StatusNotFound, "not_found", "No existe esa colección.")
		return
	}
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	ids, err := com.CollectionProjects(r.Context(), col.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	refs := make([]community.ExploreRef, len(ids))
	for i, id := range ids {
		refs[i] = community.ExploreRef{ID: id}
	}
	cards, err := com.ListedCards(r.Context(), refs)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := a.collectionBody(col)
	out.Items = a.exploreItems(cards)
	if curates {
		if out.AllProjects, err = com.CollectionRefs(r.Context(), col.ID); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	ok(w, out)
}

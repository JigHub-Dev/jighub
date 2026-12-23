package api

// Seguir las discusiones nuevas de una categoría o las que llevan una etiqueta (conv/discusiones_temas.go). Es de quien llama: pide project.read y cuenta, y
// vale también con el proyecto archivado.

import (
	"errors"
	"net/http"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/conv"
)

const (
	categoryFollowPath    = categoriesBase + "/{slug}/follow"
	discussionFollowsPath = "/api/v1/projects/{org}/{project}/discussion-follows"
	labelFollowPath       = "/api/v1/projects/{org}/{project}/discussion-labels/{label}/follow"
)

type discussionFollowsJSON struct {
	Data []conv.FollowedTopic `json:"data"`
}

func init() {
	personalWrites = append(personalWrites, "/discussion-categories/{slug}/follow", "/discussion-labels/{label}/follow")
	docs["PUT "+projectGroup+"/discussion-labels/{label}/follow"] = opDoc{Tag: tDiscs, Summary: "Seguir una etiqueta en las discusiones", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Te avisa en la web de las discusiones que se abran o se etiqueten con ella, sin correo. Sirve a personas y agentes. Es idempotente."}
	docs["DELETE "+projectGroup+"/discussion-labels/{label}/follow"] = opDoc{Tag: tDiscs, Summary: "Dejar de seguir una etiqueta en las discusiones", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Es idempotente."}
	docs["PUT "+projectGroup+"/discussion-categories/{slug}/follow"] = opDoc{Tag: tDiscs, Summary: "Seguir las discusiones nuevas de una categoría", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Te avisa en la web de las discusiones que se abran en la categoría, también de los anuncios, sin correo. Sirve a personas y agentes. Es idempotente."}
	docs["DELETE "+projectGroup+"/discussion-categories/{slug}/follow"] = opDoc{Tag: tDiscs, Summary: "Dejar de seguir una categoría de discusiones", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Es idempotente."}
	docs["GET "+projectGroup+"/discussion-follows"] = opDoc{Tag: tDiscs, Summary: "Lo que sigues en las discusiones del proyecto", Perm: authz.ProjectRead, Resp: discussionFollowsJSON{},
		Desc: "Las categorías (`kind` `category`) y etiquetas (`label`) de cuyas discusiones te avisan: `key` (con lo que se deja) y `name`."}
}

func (a *API) categoryFollow(w http.ResponseWriter, r *http.Request, c caller) {
	a.setCategoryFollow(w, r, c, true)
}

func (a *API) categoryUnfollow(w http.ResponseWriter, r *http.Request, c caller) {
	a.setCategoryFollow(w, r, c, false)
}

func (a *API) setCategoryFollow(w http.ResponseWriter, r *http.Request, c caller, on bool) {
	_, p, _, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	_, err := a.iss.Conv.FollowCategory(r.Context(), p.ID, r.PathValue("slug"), c.actor.ID, on)
	if errors.Is(err, conv.ErrNoTopic) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa categoría.")
		return
	}
	if err != nil {
		a.failConv(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) labelFollow(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	const missing = "No existe esa etiqueta en el proyecto."
	if a.iss.Labels == nil {
		fail(w, http.StatusNotFound, "not_found", missing)
		return
	}
	all, err := a.iss.Labels.Effective(r.Context(), cp)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las etiquetas.")
		return
	}
	for _, l := range all {
		if !strings.EqualFold(l.Name, r.PathValue("label")) {
			continue
		}
		if err := a.iss.Conv.FollowLabel(r.Context(), p.ID, l.ID, c.actor.ID); err != nil {
			a.failConv(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	fail(w, http.StatusNotFound, "not_found", missing)
}

func (a *API) labelUnfollow(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	if err := a.iss.Conv.UnfollowLabel(r.Context(), p.ID, c.actor.ID, r.PathValue("label")); err != nil {
		a.failConv(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) discussionFollows(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	list, err := a.iss.Conv.DiscussionFollows(r.Context(), p.ID, c.actor.ID)
	if err != nil {
		a.failConv(w, err)
		return
	}
	ok(w, discussionFollowsJSON{Data: list})
}

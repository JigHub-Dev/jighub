package api

// «Para después» (conv/para_despues.go): guardar una discusión o una página de la wiki y ver la lista propia. Guardar pide
// project.read; es de quien llama y vale también con el proyecto archivado o la sección en solo lectura.

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

const (
	savedDiscussionPath = "/api/v1/projects/{org}/{project}/discussions/{number}/save-for-later"
	savedPagePath       = "/api/v1/projects/{org}/{project}/wiki/pages/{slug}/save-for-later"
	savedLaterListPath  = "/api/v1/user/saved-for-later"
)

type savedLaterItemJSON struct {
	Project string `json:"project"`
	// Kind es «discussion» o «wiki».
	Kind    string    `json:"kind"`
	Number  int       `json:"number,omitempty"`
	Page    string    `json:"page,omitempty"`
	Title   string    `json:"title"`
	SavedAt time.Time `json:"saved_at"`
	URL     string    `json:"url"`
}

type savedLaterListJSON struct {
	Data []savedLaterItemJSON `json:"data"`
}

func init() {
	personalWrites = append(personalWrites, "/save-for-later")
	docs["PUT "+projectGroup+"/discussions/{number}/save-for-later"] = opDoc{Tag: tDiscs, Summary: "Guardar una discusión para después", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Solo la ves tú en tu lista y no avisa a nadie. Es idempotente. Caben 200 cosas por proyecto."}
	docs["DELETE "+projectGroup+"/discussions/{number}/save-for-later"] = opDoc{Tag: tDiscs, Summary: "Quitar una discusión de «para después»", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Es idempotente."}
	docs["PUT "+projectGroup+"/wiki/pages/{slug}/save-for-later"] = opDoc{Tag: tDiscs, Summary: "Guardar una página de la wiki para después", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Solo la ves tú en tu lista y no avisa a nadie. Es idempotente. Caben 200 cosas por proyecto."}
	docs["DELETE "+projectGroup+"/wiki/pages/{slug}/save-for-later"] = opDoc{Tag: tDiscs, Summary: "Quitar una página de la wiki de «para después»", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Es idempotente."}
	docs["GET "+savedLaterListPath] = opDoc{Tag: tCommunity, Summary: "Lo que guardaste para después", Perm: authz.UserRead, Resp: savedLaterListJSON{},
		Desc: "Tus discusiones y páginas de la wiki guardadas, de todos los proyectos que puedes leer con ese token, lo último primero. No salen las ocultas, borradas o de una sección apagada."}
}

func (a *API) registerSavedLater() {
	a.handle("PUT "+savedDiscussionPath, a.need(a.savedDiscussionPut))
	a.handle("DELETE "+savedDiscussionPath, a.need(a.savedDiscussionDelete))
	a.handle("PUT "+savedPagePath, a.need(a.savedPagePut))
	a.handle("DELETE "+savedPagePath, a.need(a.savedPageDelete))
	a.handle("GET "+savedLaterListPath, a.need(a.savedLaterList))
}

func (a *API) savedDiscussionPut(w http.ResponseWriter, r *http.Request, c caller) {
	a.setSavedDiscussion(w, r, c, true)
}

func (a *API) savedDiscussionDelete(w http.ResponseWriter, r *http.Request, c caller) {
	a.setSavedDiscussion(w, r, c, false)
}

func (a *API) savedPagePut(w http.ResponseWriter, r *http.Request, c caller) {
	a.setSavedPage(w, r, c, true)
}

func (a *API) savedPageDelete(w http.ResponseWriter, r *http.Request, c caller) {
	a.setSavedPage(w, r, c, false)
}

func (a *API) setSavedDiscussion(w http.ResponseWriter, r *http.Request, c caller, on bool) {
	_, p, _, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	a.setSaved(w, r, c, p, conv.SavedDiscussion, r.PathValue("number"), on)
}

func (a *API) setSavedPage(w http.ResponseWriter, r *http.Request, c caller, on bool) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if a.iss.Conv == nil || p.WikiOff {
		fail(w, http.StatusNotFound, "not_found", "Este proyecto no tiene wiki.")
		return
	}
	a.setSaved(w, r, c, p, conv.SavedWikiPage, r.PathValue("slug"), on)
}

func (a *API) setSaved(w http.ResponseWriter, r *http.Request, c caller, p store.Project, kind, key string, on bool) {
	err := a.iss.Conv.SaveLater(r.Context(), p.ID, c.actor.ID, kind, key, on)
	switch {
	case errors.Is(err, conv.ErrSavedLaterMissing):
		fail(w, http.StatusNotFound, "not_found", "No existe esa discusión o página.")
	case errors.Is(err, conv.ErrSavedLaterFull):
		fail(w, http.StatusConflict, "conflict", "Ya guardaste "+strconv.Itoa(conv.SavedLaterMax)+" cosas de este proyecto: quita alguna antes de guardar otra.")
	case err != nil:
		a.failConv(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *API) savedLaterList(w http.ResponseWriter, r *http.Request, c caller) {
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	if a.iss.Conv == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return
	}
	ctx := r.Context()
	failRead := func(err error) {
		slog.ErrorContext(ctx, "api: guardado para después", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que guardaste.")
	}
	items, err := a.iss.Conv.MySavedLater(ctx, u.ID)
	if err != nil {
		failRead(err)
		return
	}
	out := savedLaterListJSON{Data: []savedLaterItemJSON{}}
	if len(items) == 0 {
		ok(w, out)
		return
	}
	ids := make([]uuid.UUID, len(items))
	for i, x := range items {
		ids[i] = x.Project
	}
	visible, err := a.d.Authz.VisibleAmong(ctx, c.actor, ids)
	if err != nil {
		failRead(err)
		return
	}
	slugs, err := a.d.Q.ListOrgSlugsOfProjects(ctx, ids)
	if err != nil {
		failRead(err)
		return
	}
	orgs := make(map[uuid.UUID]string, len(slugs))
	for _, o := range slugs {
		orgs[o.ID] = o.OrgSlug
	}
	readable := make(map[uuid.UUID]store.Project, len(visible))
	for _, p := range visible {
		if a.can(ctx, c, authz.ProjectRead, p) {
			readable[p.ID] = p
		}
	}
	for _, x := range items {
		p, found := readable[x.Project]
		if !found || !conv.SavedLaterShown(p, x.Kind) {
			continue
		}
		name := orgs[p.ID] + "/" + p.Slug
		item := savedLaterItemJSON{Project: name, Kind: x.Kind, Title: x.Title, SavedAt: x.At}
		if x.Kind == conv.SavedWikiPage {
			item.Page, item.URL = x.Slug, a.webURL("/"+name+"/wiki/"+x.Slug)
		} else {
			item.Number, item.URL = int(x.Number), a.webURL("/"+name+"/discusiones/"+strconv.Itoa(int(x.Number)))
		}
		out.Data = append(out.Data, item)
	}
	ok(w, out)
}

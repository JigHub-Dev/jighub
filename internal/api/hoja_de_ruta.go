package api

// Hoja de ruta de un proyecto y de una organización (docs/diseno/HOJA-DE-RUTA.md): lo mismo que las dos páginas, con los mismos
// permisos. Los proyectos públicos, sin cuenta.

import (
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/roadmap"
)

func (a *API) registerRoadmap() {
	a.handle("GET /api/v1/projects/{org}/{project}/roadmap", a.any(a.projectRoadmap))
	a.handle("GET /api/v1/orgs/{org}/roadmap", a.any(a.orgRoadmap))
}

func (a *API) roadmapSource() roadmap.Source {
	var src roadmap.Source
	if a.iss.Issues != nil {
		src.Milestones = a.iss.Issues
	}
	if a.rel.Rels != nil {
		src.Releases = a.rel.Rels
	}
	return src
}

func (a *API) projectRoadmap(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	a.sendRoadmap(w, r, []roadmap.Ref{{Org: org.Slug, Project: p, Base: a.base(org, p)}}, true)
}

func (a *API) orgRoadmap(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	visible, err := a.visibleInOrg(ctx, c.actor, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	var refs []roadmap.Ref
	for _, p := range visible {
		if p.OrgID != org.ID || p.ArchivedAt.Valid || p.JigdDoubtMs != nil {
			continue
		}
		refs = append(refs, roadmap.Ref{Org: org.Slug, Project: p, Base: a.base(org, p)})
	}
	if len(refs) == 0 && !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	a.sendRoadmap(w, r, refs, false)
}

func (a *API) sendRoadmap(w http.ResponseWriter, r *http.Request, refs []roadmap.Ref, detail bool) {
	road, err := roadmap.Load(r.Context(), a.roadmapSource(), refs, detail, time.Now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la hoja de ruta.")
		return
	}
	ok(w, road)
}

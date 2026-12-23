package web

import (
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/rls"
	hoja "jighub/internal/roadmap"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

// La hoja de ruta de un proyecto y la de una organización (docs/diseno/HOJA-DE-RUTA.md). La ve quien puede leer el proyecto;
// la de la organización solo junta los proyectos que quien mira puede leer.

func (s *Server) registerHojaDeRuta(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/hoja-de-ruta", s.project(s.roadmapPage))
}

func (s *Server) registerOrgHojaDeRuta(g *http.ServeMux) {
	g.HandleFunc("GET /orgs/{org}/hoja-de-ruta", s.orgRoadmapPage)
}

// RoadmapVM es el dato de las dos páginas.
type RoadmapVM struct {
	Page
	Road hoja.Roadmap
	// Org dice que junta varios proyectos: cada fila nombra el suyo.
	Org bool
	// Base es la del proyecto; vacía en la de la organización.
	Base string
	// Slug es la organización, en la suya.
	Slug string
	// IssuesOff: el proyecto tiene los issues apagados y la hoja solo lleva versiones.
	IssuesOff bool
}

func (s *Server) roadmapSource() hoja.Source {
	src := hoja.Source{Milestones: s.issues}
	if s.rels != nil {
		src.Releases = s.rels
	}
	return src
}

func (s *Server) roadmapPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "hoja-de-ruta", "Hoja de ruta", Crumb{Label: "Hoja de ruta"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	road, err := hoja.Load(ctx, s.roadmapSource(), []hoja.Ref{{Org: ref.Org.Slug, Project: ref.Project, Base: ref.Base()}}, true, time.Now())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la hoja de ruta", err.Error())
		return
	}
	s.render(w, r, http.StatusOK, roadmapView(RoadmapVM{Page: pg, Road: road, Base: ref.Base(), IssuesOff: secciones.Off(ref.Project, secciones.Issues)}))
}

func (s *Server) orgRoadmapPage(w http.ResponseWriter, r *http.Request) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	var up *store.User
	if u, logged := s.currentUser(r); logged {
		up = &u
	}
	actor := actorOf(up)
	if s.strongAuthWall(w, r, org, actor) {
		return
	}
	all, _ := s.visibleProjects(r.Context(), up)
	ctx := rls.WithOrg(r.Context(), org.ID)
	var refs []hoja.Ref
	for _, p := range all {
		if p.OrgID != org.ID || p.ArchivedAt.Valid || p.JigdDoubtMs != nil {
			continue
		}
		refs = append(refs, hoja.Ref{Org: org.Slug, Project: p, Base: ProjectRef{Org: org, Project: p}.Base()})
	}
	// Sin nada que leer, a quien tampoco puede leer la organización le responde como lo que no existe.
	if len(refs) == 0 && !s.authz.Can(ctx, actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return
	}
	road, err := hoja.Load(ctx, s.roadmapSource(), refs, false, time.Now())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la hoja de ruta", err.Error())
		return
	}
	pg := s.liteUser(w, r, up, "", "Hoja de ruta de "+org.Name, Crumb{Label: org.Name, Href: "/" + org.Slug}, Crumb{Label: "Hoja de ruta"})
	s.render(w, r, http.StatusOK, roadmapView(RoadmapVM{Page: pg, Road: road, Org: true, Slug: org.Slug}))
}

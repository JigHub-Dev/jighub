package web

import (
	"net/http"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/rls"
	hoja "jighub/internal/roadmap"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// La hoja de ruta de un proyecto y la de una organización (docs/diseno/HOJA-DE-RUTA.md). La ve quien puede leer el proyecto;
// la de la organización solo junta los proyectos que quien mira puede leer.

func (s *Server) registerHojaDeRuta(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/hoja-de-ruta", s.project(s.roadmapPage))
}

func (s *Server) registerOrgHojaDeRuta(g *http.ServeMux) {
	g.HandleFunc("GET /orgs/{org}/hoja-de-ruta", s.orgRoadmapPage)
}

func (s *Server) roadmapSource() hoja.Source {
	src := hoja.Source{Milestones: s.issues}
	if s.rels != nil {
		src.Releases = s.rels
	}
	return src
}

func (s *Server) roadmapPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "hoja-de-ruta", textos.IssuesTRoadmap.T(r.Context()), vbase.Crumb{Label: textos.IssuesTRoadmap.T(r.Context())})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	road, err := hoja.Load(ctx, s.roadmapSource(), []hoja.Ref{{Org: ref.Org.Slug, Project: ref.Project, Base: ref.Base()}}, true, time.Now())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesTReadRoadmapFail.T(r.Context()), idioma.Mensaje(ctx, err))
		return
	}
	s.render(w, r, http.StatusOK, vtrabajo.RoadmapView(vtrabajo.RoadmapVM{Page: pg, Road: road, Base: ref.Base(), IssuesOff: secciones.Off(ref.Project, secciones.Issues)}))
}

func (s *Server) orgRoadmapPage(w http.ResponseWriter, r *http.Request) {
	var up *store.User
	if u, logged := s.currentUser(r); logged {
		up = &u
	}
	org, refs, ok := s.orgMilestoneScope(w, r, up) // el mismo alcance que los hitos de la organización
	if !ok {
		return
	}
	ctx := rls.WithOrg(r.Context(), org.ID)
	road, err := hoja.Load(ctx, s.roadmapSource(), refs, false, time.Now())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesTReadRoadmapFail.T(r.Context()), idioma.Mensaje(ctx, err))
		return
	}
	pg := s.liteUser(w, r, up, "", textos.IssuesTRoadmapOf.T(r.Context(), org.Name), vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: textos.IssuesTRoadmap.T(r.Context())})
	s.render(w, r, http.StatusOK, vtrabajo.RoadmapView(vtrabajo.RoadmapVM{Page: pg, Road: road, Org: true, Slug: org.Slug}))
}

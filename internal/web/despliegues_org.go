package web

// GET /orgs/{org}/entornos: qué hay puesto en cada entorno de cada proyecto de la organización que se puede ver.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) orgEnvironments(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	visible, err := s.authz.VisibleProjects(r.Context(), c.Actor)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	var mine []store.Project
	for _, p := range visible {
		if p.OrgID == org.ID {
			mine = append(mine, p)
		}
	}
	list, truncated, err := s.deploys.Across(r.Context(), c.Actor, mine)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.OrgEnvsView(vcodigo.OrgEnvsVM{OrgVM: s.orgBase(w, r, u, c, org, role, "proyectos", "Entornos"), List: list, Truncated: truncated}))
}

package web

// «Borrar proyectos solo con margen» de una organización (internal/onboarding/margen_de_borrado.go).

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/margen-de-borrado", s.acct(s.deletionGracePage))
		g.HandleFunc("POST /orgs/{org}/margen-de-borrado", s.acct(s.deletionGracePost))
	})
	vbase.AuditText(onboarding.ActDeletionGrace, textos.OrgDAuditGrace)
}

func (s *Server) deletionGracePage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok || !s.onbReady(w, r) {
		return
	}
	if !s.onb.MaySetGrace(r.Context(), c, org) {
		s.fail(w, r, http.StatusForbidden, textos.OrgDOwnerChanges.T(r.Context()), textos.OrgDAskOwner.T(r.Context(), org.Slug))
		return
	}
	on, err := s.onb.RequiresGrace(r.Context(), org)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDCantLoadPage.T(r.Context()), textos.OrgAOurFault.T(r.Context()))
		return
	}
	s.render(w, r, http.StatusOK, vbase.DeletionGraceView(vbase.DeletionGraceVM{OrgVM: s.orgBase(w, r, u, c, org, role, "margen", textos.OrgDGraceTitle.T(r.Context())), On: on}))
}

func (s *Server) deletionGracePost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "margen") == "si"
	msg := textos.OrgDProjectsImmediate.T(r.Context())
	if on {
		msg = textos.OrgDProjectsGraceOnly.T(r.Context())
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/margen-de-borrado", s.onb.SetRequiresGrace(r.Context(), c, org, on), msg)
}

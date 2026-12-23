package web

// «Borrar proyectos solo con margen» de una organización (internal/onboarding/margen_de_borrado.go).

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/margen-de-borrado", s.acct(s.deletionGracePage))
		g.HandleFunc("POST /orgs/{org}/margen-de-borrado", s.acct(s.deletionGracePost))
	})
	auditLabels[onboarding.ActDeletionGrace] = "Cambió el margen obligatorio al borrar proyectos"
}

// DeletionGraceVM es la página del margen obligatorio.
type DeletionGraceVM struct {
	OrgVM
	On bool
}

func (s *Server) deletionGracePage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok || !s.onbReady(w, r) {
		return
	}
	if !s.onb.MaySetGrace(r.Context(), c, org) {
		s.fail(w, r, http.StatusForbidden, "Esto lo cambia un dueño", "Pídeselo a un dueño de "+org.Slug+".")
		return
	}
	on, err := s.onb.RequiresGrace(r.Context(), org)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos cargar la página", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	s.render(w, r, http.StatusOK, deletionGraceView(DeletionGraceVM{OrgVM: s.orgBase(w, r, u, c, org, role, "nombre", "Margen al borrar"), On: on}))
}

func (s *Server) deletionGracePost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "margen") == "si"
	msg := "Los proyectos se pueden borrar en el momento."
	if on {
		msg = "Desde ahora los proyectos solo se borran con margen."
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/margen-de-borrado", s.onb.SetRequiresGrace(r.Context(), c, org, on), msg)
}

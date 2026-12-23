package web

// «Borrar la organización» (docs/diseno/borrar-organizacion.md): la página y su confirmación. Las reglas están en
// internal/accounts/borrar_org.go.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/borrar", s.acct(s.orgDeletion))
		g.HandleFunc("POST /orgs/{org}/borrar", s.acct(s.fresh(s.orgDeletePost)))
	})
	auditLabels[audit.OrgDeleted] = "Borró la organización"
}

// OrgDeletionVM es la página de borrar la organización. Left es lo que hoy lo impide.
type OrgDeletionVM struct {
	OrgVM
	Left []string
}

func (s *Server) orgDeletion(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	left, err := s.accounts.OrgDeletionPreview(r.Context(), c, org)
	if accounts.KindOf(err) == accounts.KindForbidden {
		s.fail(w, r, http.StatusForbidden, "Una organización la borra un dueño", "Pídeselo a un dueño de "+org.Slug+".")
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos cargar la página", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	s.render(w, r, http.StatusOK, orgDeletionPage(OrgDeletionVM{OrgVM: s.orgBase(w, r, u, c, org, role, "nombre", "Borrar"), Left: left}))
}

func (s *Server) orgDeletePost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	if err := s.accounts.DeleteOrg(r.Context(), c, org, formVal(r, "confirmar")); err != nil {
		s.finish(w, r, "/orgs/"+org.Slug+"/borrar", err, "")
		return
	}
	s.cache.drop("")
	s.finish(w, r, "/orgs", nil, "Organización "+org.Slug+" borrada.")
}

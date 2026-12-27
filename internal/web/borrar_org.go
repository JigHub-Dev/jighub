package web

// «Borrar la organización» (docs/diseno/borrar-organizacion.md): la página y su confirmación. Las reglas están en
// internal/accounts/borrar_org.go.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/borrar", s.acct(s.orgDeletion))
		g.HandleFunc("POST /orgs/{org}/borrar", s.acct(s.fresh(s.orgDeletePost)))
	})
	vbase.AuditLabels[audit.OrgDeleted] = textos.CuentasEmpresaAuditOrgBorrada.En(idioma.ES)
}

func (s *Server) orgDeletion(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	left, err := s.accounts.OrgDeletionPreview(r.Context(), c, org)
	if accounts.KindOf(err) == accounts.KindForbidden {
		s.fail(w, r, http.StatusForbidden, textos.CuentasEmpresaBorrarSoloDueno.T(r.Context()), textos.CuentasEmpresaBorrarPideselo.T(r.Context(), org.Slug))
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaNoCargada.T(r.Context()), textos.CuentasEmpresaFalloNuestro.T(r.Context()))
		return
	}
	s.render(w, r, http.StatusOK, vcuentas.OrgDeletionPage(vcuentas.OrgDeletionVM{OrgVM: s.orgBase(w, r, u, c, org, role, "borrar", textos.CuentasEmpresaBorrar.T(r.Context())), Left: left}))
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
	s.finish(w, r, "/orgs", nil, textos.CuentasEmpresaBorrada.T(r.Context(), org.Slug))
}

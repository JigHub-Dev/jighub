package web

// «Resumen de seguridad» de una organización (internal/accounts/cumplimiento.go).

import (
	"log/slog"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/seguridad/resumen", s.acct(s.orgCompliancePage))
	})
}

func (s *Server) orgCompliancePage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	rep, err := s.accounts.OrgCompliance(r.Context(), c, org)
	if err != nil {
		if accounts.KindOf(err) == accounts.KindForbidden {
			s.fail(w, r, http.StatusForbidden, textos.OrgCSoloParaDuenos.T(r.Context()), textos.OrgCResumenLoVenDuenos.T(r.Context()))
			return
		}
		slog.ErrorContext(r.Context(), "no se pudo armar el resumen de seguridad", "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCSinResumen.T(r.Context()), textos.OrgCFalloRegistro.T(r.Context()))
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vadmin.OrgCompliancePageView(vadmin.OrgComplianceVM{OrgVM: s.orgBase(w, r, u, c, org, role, "seguridad", textos.OrgCResumenSeguridad.T(r.Context())), Summary: rep}))
}

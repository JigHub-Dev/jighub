package web

// «Solo miembros con correo de un dominio verificado», en la pestaña Seguridad (internal/accounts/dominio_miembros.go).

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("POST /orgs/{org}/seguridad/dominio-miembros", s.acct(s.memberDomainSave))
	})
	vbase.AuditLabels[audit.OrgMemberDomainOn] = textos.CuentasEmpresaAuditDominioSi.En(idioma.ES)
	vbase.AuditLabels[audit.OrgMemberDomainOff] = textos.CuentasEmpresaAuditDominioNo.En(idioma.ES)
}

func (s *Server) memberDomainSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "exigir") == "si"
	msg := textos.CuentasEmpresaDominioCualquiera.T(r.Context())
	if on {
		msg = textos.CuentasEmpresaDominioSoloVerif.T(r.Context())
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/seguridad", s.accounts.SetMemberDomain(r.Context(), c, org, on), msg)
}

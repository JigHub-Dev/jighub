package web

// «Solo miembros con correo de un dominio verificado», en la pestaña Seguridad (internal/accounts/dominio_miembros.go).

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("POST /orgs/{org}/seguridad/dominio-miembros", s.acct(s.memberDomainSave))
	})
	vbase.AuditLabels[audit.OrgMemberDomainOn] = "Limitó los miembros a sus dominios verificados"
	vbase.AuditLabels[audit.OrgMemberDomainOff] = "Dejó de limitar los miembros por dominio"
}

func (s *Server) memberDomainSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "exigir") == "si"
	msg := "Ya se puede sumar a cuentas con cualquier correo."
	if on {
		msg = "Desde ahora solo entra como miembro quien tenga un correo de tus dominios verificados."
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/seguridad", s.accounts.SetMemberDomain(r.Context(), c, org, on), msg)
}

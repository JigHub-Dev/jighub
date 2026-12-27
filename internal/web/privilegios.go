package web

// Privilegios de los miembros (internal/web/ayuda/reglas.md): se guardan desde Organización → Reglas.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(string(audit.OrgMemberPrivilegesChanged), textos.OrgGCambioPrivilegios)
}

func (s *Server) memberPrivilegesSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.SetMemberPrivileges(r.Context(), c, org, accounts.MemberPrivilegesInput{
		OwnersCreateProjects: formVal(r, "solo_duenos_proyectos") == "si", OwnersCreateTeams: formVal(r, "solo_duenos_equipos") == "si",
		MaxVisibility: formVal(r, "tope_miembros"), BaseRole: formVal(r, "permiso_base"),
		OwnersInviteOutside: formVal(r, "solo_duenos_invitan_fuera") == "si"})
	s.finish(w, r, "/orgs/"+org.Slug+"/reglas", err, textos.OrgGPrivilegiosGuardados.T(r.Context()))
}

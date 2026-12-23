package api

// Privilegios de los miembros (internal/web/ayuda/reglas.md), solo lectura: cambiarlos es de una persona dueña con su
// sesión en la web.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/store"
)

type memberPrivilegesJSON struct {
	// ProjectCreation y TeamCreation: owners o maintainers.
	ProjectCreation string `json:"project_creation"`
	TeamCreation    string `json:"team_creation"`
	// MemberMaxVisibility es lo más abierto que deja un proyecto quien no es dueño: public (sin tope), internal o private.
	MemberMaxVisibility string `json:"member_max_visibility"`
	// MemberBaseRole es lo más que da ser miembro en los proyectos internos y públicos: org_role (su rol), reader o contributor.
	MemberBaseRole string `json:"member_base_role"`
	// OutsideInvitations: quién da acceso a gente de fuera: owners o project_owners.
	OutsideInvitations string `json:"outside_invitations"`
}

const memberPrivilegesRoute = "GET /api/v1/orgs/{org}/member-privileges"

func init() {
	docs[memberPrivilegesRoute] = opDoc{Tag: tOrgs, Summary: "Privilegios de los miembros", Perm: authz.OrgRead, Resp: memberPrivilegesJSON{},
		Desc: "Lo que pueden los miembros que no son dueños: crear proyectos y equipos, hasta qué visibilidad abrir un proyecto el permiso base en los internos y públicos y quién invita a gente de fuera. Vale también para sus agentes. Solo lectura: se cambia en la web."}
}

func (a *API) registerMemberPrivileges() {
	a.handle(memberPrivilegesRoute, a.need(a.memberPrivileges))
}

func memberPrivilegesOut(p store.OrgMemberPrivilege) memberPrivilegesJSON {
	who := func(owners bool) string {
		if owners {
			return "owners"
		}
		return "maintainers"
	}
	out := memberPrivilegesJSON{ProjectCreation: who(p.OwnersCreateProjects), TeamCreation: who(p.OwnersCreateTeams), MemberMaxVisibility: p.MaxVisibility}
	if out.MemberMaxVisibility == "" {
		out.MemberMaxVisibility = authz.VisPublic
	}
	if out.MemberBaseRole = p.BaseRole; out.MemberBaseRole == "" {
		out.MemberBaseRole = "org_role"
	}
	out.OutsideInvitations = "project_owners"
	if p.OwnersInviteOutside {
		out.OutsideInvitations = "owners"
	}
	return out
}

func (a *API) memberPrivileges(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	p, err := authz.PrivilegesOf(r.Context(), a.d.Q, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los privilegios.")
		return
	}
	ok(w, memberPrivilegesOut(p))
}

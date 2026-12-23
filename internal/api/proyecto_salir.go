package api

// Salir de un proyecto por la API, con project.leave marcado: quita el acceso que la persona tiene a su nombre, como «Dejar el
// proyecto» en la web (accounts.LeaveProject).

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const projectLeaveRoute = "DELETE /api/v1/projects/{org}/{project}/membership"

func (a *API) registerProjectLeave() {
	a.handle(projectLeaveRoute, a.need(a.projectLeave))
}

func init() {
	docs[projectLeaveRoute] = opDoc{Tag: tProys, Summary: "Salir de un proyecto", Perm: authz.ProjectLeave, NoContent: true,
		Desc: "Quitas el acceso que tienes a tu nombre, con lo que se apoyaba en él; lo que llega por un equipo o por la organización sigue. " +
			"Para volver tiene que dártelo otra persona. Pide `project.leave` marcado en un token personal o en la sesión de `jh`. Un agente no puede."}
}

func (a *API) projectLeave(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Salir de un proyecto lo decide una persona.")
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLeave, p) {
		a.deny(w, r, c, authz.ProjectLeave, "project", p.Slug)
		return
	}
	if err := a.d.Accounts.LeaveProject(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

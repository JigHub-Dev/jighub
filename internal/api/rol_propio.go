package api

// El rol propio en el «no» de un proyecto. Solo se dice de un proyecto que quien llama puede leer.

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// deniedProject es el proyecto del «no»: el de su id o, si no lo lleva, el de la ruta.
func (a *API) deniedProject(r *http.Request, id string) (store.Project, bool) {
	ctx := r.Context()
	if pid, err := uuid.Parse(id); err == nil {
		p, err := a.d.Q.GetProjectByID(ctx, pid)
		return p, err == nil
	}
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil {
		return store.Project{}, false
	}
	p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	return p, err == nil
}

// withOwnRole añade tu rol al «no». Si el rol sí alcanza, además cambia el motivo por el verdadero (el alcance del token o un
// freno), para no pedir un rol que ya se tiene.
func (a *API) withOwnRole(r *http.Request, c caller, act authz.Action, id, msg string, d denial) (string, denial) {
	if c.actor.IsAnonymous() {
		return msg, d
	}
	ctx := r.Context()
	p, found := a.deniedProject(r, id)
	if !found || !a.can(ctx, c, authz.ProjectRead, p) {
		return msg, d
	}
	res := authz.ProjectRes(p)
	role, err := a.d.Authz.ProjectRole(ctx, c.actor, res)
	if err != nil {
		return msg, d
	}
	label := "ninguno"
	if role.Rank() > 0 {
		label = "«" + role.Label() + "»"
	}
	d.YourRole = string(role)
	if d.Reason == "role" && d.Role != "" && role.AtLeast(authz.Role(d.Role)) {
		if why, _ := a.whyNot(ctx, c, act, res); why.Reason != "role" {
			d.Reason, d.How = why.Reason, why.How
			perm := authz.TokenPermission(act)
			msg = "No alcanza para «" + authz.ActionLabel(perm) + "» (" + string(perm) + ") aquí, aunque tu rol basta. " + why.How
		}
	}
	if need := authz.Role(d.Role); d.Reason == "role" && d.Role != "" && !role.AtLeast(need) {
		if why := a.baseCap(ctx, c, p.OrgID, p.Visibility, need); why != "" { // permiso_base.go
			perm := authz.TokenPermission(act)
			d.Reason, d.How = "org_policy", why
			msg = "No alcanza para «" + authz.ActionLabel(perm) + "» (" + string(perm) + ") aquí. " + why
		}
	}
	return msg + " Tu rol en este proyecto: " + label + ".", d
}

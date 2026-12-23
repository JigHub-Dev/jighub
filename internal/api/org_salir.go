package api

// Salir de una organización por la API, con org.leave marcado. Solo una persona que no sea dueña; lo demás es lo de la web
// (accounts.RemoveMember).

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const orgLeaveRoute = "DELETE /api/v1/orgs/{org}/membership"

func (a *API) registerOrgLeave() {
	a.handle(orgLeaveRoute, a.need(a.orgLeave))
}

func init() {
	docs[orgLeaveRoute] = opDoc{Tag: tOrgs, Summary: "Salir de una organización", Perm: authz.OrgLeave, NoContent: true,
		Desc: "Sales tú, con lo que tenías en ella; para volver hace falta otra invitación. Pide `org.leave` marcado en un token personal o en la sesión de `jh`. " +
			"Un agente no puede, y un dueño sale desde la web."}
}

func (a *API) orgLeave(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	missing := func() {
		fail(w, http.StatusNotFound, "not_found", "No eres miembro de esa organización.")
	}
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if errors.Is(err, pgx.ErrNoRows) {
		missing()
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return
	}
	role, err := a.d.Authz.OrgRole(ctx, c.actor, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return
	}
	if role == authz.RoleNone {
		missing()
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Salir de una organización lo decide una persona.")
		return
	}
	if c.actor.Token == nil || c.actor.Token.ProjectBounded(org.ID) || !a.d.Authz.Can(ctx, c.actor, authz.OrgLeave, authz.OrgRes(org.ID)) {
		a.deny(w, r, c, authz.OrgLeave, "org", org.Slug)
		return
	}
	if role.AtLeast(authz.RoleOwner) {
		fail(w, http.StatusForbidden, "forbidden", "Un dueño sale desde la web: cambiar quién es dueño no se hace con un token.")
		return
	}
	if !a.accountsReady(w) {
		return
	}
	if err := a.d.Accounts.RemoveMember(ctx, accounts.Caller{Actor: c.actor, IP: c.ip}, org, c.actor.ID); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

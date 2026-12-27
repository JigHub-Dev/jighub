package api

// Quitar colaboradores externos por la API, con org.outside.remove marcado.

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const outsideRemoveRoute = "DELETE /api/v1/orgs/{org}/outside-collaborators/{account}"

type outsideRemovedJSON struct {
	Account  string   `json:"account"`
	Projects []string `json:"projects"`
	Removed  bool     `json:"removed"`
}

func (a *API) registerOutsideRemove() {
	a.handle(outsideRemoveRoute, a.need(a.outsideAccountRemove))
}

func init() {
	docs[outsideRemoveRoute] = opDoc{Tag: tOrgs, Summary: "Quitar el acceso a un colaborador externo", Perm: authz.OrgOutsideRemove, Resp: outsideRemovedJSON{},
		Query: []Param{{Name: "confirm", In: "query", Type: "boolean", Desc: "Con `true` quita el acceso; sin él no quita nada y dice a qué proyectos llega."},
			{Name: "project", In: "query", Type: "string", Desc: "Solo el acceso a ese proyecto de la organización (su identificador); sin él, todo."}},
		Desc: "Con `project` quita ese acceso; sin él, todo lo que la cuenta tiene en la organización (también sus tokens, runners e invitaciones). " +
			"Sin `confirm=true` no quita nada: dice a qué proyectos llega. Pide `org.outside.remove` marcado y ser dueño (o que lo sea quien responde por el agente)."}
}

func (a *API) outsideAccountRemove(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	if c.actor.Token.ProjectBounded(org.ID) || !a.d.Authz.Can(ctx, c.actor, authz.OrgOutsideRemove, authz.OrgRes(org.ID)) {
		a.deny(w, r, c, authz.OrgOutsideRemove, "org", org.Slug)
		return
	}
	if !a.accountsReady(w) {
		return
	}
	u, err := a.d.Q.GetUserByHandle(ctx, strings.TrimPrefix(r.PathValue("account"), "@"))
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusNotFound, "not_found", "Esa cuenta no es colaboradora externa de la organización.")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	confirm := r.URL.Query().Get("confirm") == "true"
	projects, err := a.d.Accounts.RemoveOutsideAccess(ctx, accounts.Caller{Actor: c.actor, IP: c.ip}, org, u.ID, r.URL.Query().Get("project"), confirm)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, outsideRemovedJSON{Account: u.Handle, Projects: append([]string{}, projects...), Removed: confirm})
}

package api

// Pedir entrar en una organización por la API (internal/accounts/org_peticiones.go). Contestar es de la web.

import (
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const orgAccessRequestsRoute = "/api/v1/orgs/{org}/access-requests"

type orgAccessRequestIn struct {
	Note string `json:"note,omitempty"`
}

type orgAccessRequestJSON struct {
	ID          string    `json:"id"`
	Account     string    `json:"account"`
	DisplayName string    `json:"display_name"`
	Note        string    `json:"note,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

func (a *API) registerOrgAccessRequests() {
	a.handle("GET "+orgAccessRequestsRoute, a.need(a.orgAccessRequestList))
	a.handle("POST "+orgAccessRequestsRoute, a.need(a.orgAccessRequestCreate))
	a.handle("DELETE "+orgAccessRequestsRoute, a.need(a.orgAccessRequestWithdraw))
}

func init() {
	docs["GET "+orgAccessRequestsRoute] = opDoc{Tag: tOrgs, Summary: "Peticiones para entrar que esperan", Perm: authz.OrgInvites, Resp: []orgAccessRequestJSON{},
		Desc: "Para un dueño; con un token, `org.invites` marcado. Se aceptan o se rechazan en la web."}
	docs["POST "+orgAccessRequestsRoute] = opDoc{Tag: tOrgs, Summary: "Pedir entrar en una organización", Perm: authz.UserCommunity, Body: orgAccessRequestIn{}, NoContent: true,
		Desc: "Solo una persona, para sí, en una organización que ya puede ver; una que no ve contesta como la que no existe. `note`, hasta 500 caracteres."}
	docs["DELETE "+orgAccessRequestsRoute] = opDoc{Tag: tOrgs, Summary: "Retirar tu petición para entrar", Perm: authz.UserCommunity, NoContent: true}
}

func (a *API) orgAccessRequestList(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.accountsReady(w) {
		return
	}
	who := accounts.Caller{Actor: c.actor, IP: c.ip}
	org, err := a.d.Accounts.OrgForAccessRequest(r.Context(), who, r.PathValue("org"))
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	rows, err := a.d.Accounts.OrgAccessRequests(r.Context(), who, org)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := make([]orgAccessRequestJSON, len(rows))
	for i, x := range rows {
		out[i] = orgAccessRequestJSON{ID: x.ID.String(), Account: x.Handle, DisplayName: x.DisplayName, Note: x.Note, CreatedAt: x.CreatedAt.Time.UTC()}
	}
	ok(w, out)
}

func (a *API) orgAccessRequestCreate(w http.ResponseWriter, r *http.Request, c caller) {
	var in orgAccessRequestIn
	if !a.accountsReady(w) || !readStrict(w, r, &in) {
		return
	}
	if err := a.d.Accounts.RequestOrgAccess(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, r.PathValue("org"), in.Note); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) orgAccessRequestWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.accountsReady(w) {
		return
	}
	if err := a.d.Accounts.WithdrawOrgAccessRequest(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, r.PathValue("org")); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

package api

// Pedir acceso a un proyecto por la API (internal/accounts/accesos_peticiones.go). Contestar es de la web.

import (
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const accessRequestsRoute = "/api/v1/projects/{org}/{project}/access-requests"

type accessRequestIn struct {
	Role string `json:"role"`
	Note string `json:"note,omitempty"`
}

type accessRequestJSON struct {
	ID          string    `json:"id"`
	Account     string    `json:"account"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	Note        string    `json:"note,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	// RenewsUntil: la petición renueva un acceso que caduca en esa fecha.
	RenewsUntil *time.Time `json:"renews_until,omitempty"`
}

func (a *API) registerAccessRequests() {
	a.handle("GET "+accessRequestsRoute, a.need(a.accessRequestList))
	a.handle("POST "+accessRequestsRoute, a.need(a.accessRequestCreate))
	a.handle("DELETE "+accessRequestsRoute, a.need(a.accessRequestWithdraw))
}

func init() {
	docs["GET "+accessRequestsRoute] = opDoc{Tag: tProys, Summary: "Peticiones de acceso que esperan", Perm: authz.ProjectSettings, Resp: []accessRequestJSON{},
		Desc: "Para quien mantiene el proyecto. Se aceptan o se rechazan en la web."}
	docs["POST "+accessRequestsRoute] = opDoc{Tag: tProys, Summary: "Pedir acceso a un proyecto", Perm: authz.ProjectComment, Body: accessRequestIn{}, Status: 201,
		Desc: "`role` es `reader`, `contributor` o `maintainer`; `note`, hasta 500 caracteres. Solo una persona, para sí, en un proyecto que ya puede ver. Con el rol que ya tiene con fecha, pide renovarlo (cuando faltan menos de 30 días)."}
	docs["DELETE "+accessRequestsRoute] = opDoc{Tag: tProys, Summary: "Retirar tu petición de acceso", Perm: authz.ProjectComment, NoContent: true}
}

func (a *API) accessRequestList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	rows, err := a.d.Accounts.AccessRequests(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	renews, err := a.d.Accounts.AccessRenewals(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := make([]accessRequestJSON, len(rows))
	for i, x := range rows {
		out[i] = accessRequestJSON{ID: x.ID.String(), Account: x.Handle, DisplayName: x.DisplayName, Role: x.Role, Note: x.Note, CreatedAt: x.CreatedAt.Time.UTC()}
		if until, ok := renews[x.ID]; ok {
			until = until.UTC()
			out[i].RenewsUntil = &until
		}
	}
	ok(w, out)
}

func (a *API) accessRequestCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	var in accessRequestIn
	if !good || !a.accountsReady(w) || !readStrict(w, r, &in) {
		return
	}
	if err := a.d.Accounts.RequestProjectAccess(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, authz.Role(in.Role), in.Note); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (a *API) accessRequestWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	if err := a.d.Accounts.WithdrawAccessRequest(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

package api

// El estado de la identidad de empresa (SSO y SCIM) de una organización (internal/accounts/identidad.go). Solo lectura:
// configurar el SSO o emitir tokens SCIM lo hace una persona en la web.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

func init() {
	docs["GET /api/v1/orgs/{org}/identity"] = opDoc{Tag: tOrgs, Summary: "Estado del SSO y de SCIM de la organización", Perm: authz.OrgSecurityRead, Resp: accounts.IdentityStatus{},
		Desc: "Conexión SSO (protocolo, si está activa y probada, fechas que caducan y entradas rechazadas de 30 días) y sincronización SCIM (última llamada, personas, equipos y tokens sin su valor). Solo un dueño (con un token, el permiso se marca)."}
}

func (a *API) identityStatus(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	st, err := a.d.Accounts.OrgIdentity(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, st)
}

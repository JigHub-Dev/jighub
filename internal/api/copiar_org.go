package api

// `GET /api/v1/orgs/{org}/config-compare?from=`: en qué se diferencia la configuración de dos organizaciones de la misma
// dueña (internal/copiarorg). Solo lee: copiar lo hace una persona en la web.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/copiarorg"
)

const configCompareRoute = "/api/v1/orgs/{org}/config-compare"

func init() {
	docs["GET "+configCompareRoute] = opDoc{Tag: tOrgs, Summary: "Comparar la configuración con otra organización", Perm: authz.OrgSecurityRead, Resp: copiarorg.Report{},
		Query: []Param{{Name: "from", In: "query", Type: "string", Required: true, Desc: "La otra organización (nombre corto): la que se tomaría como origen."}},
		Desc: "Privilegios de los miembros, seguridad, roles propios y equipos. Hay que ser dueño de las dos (con un token, el permiso se marca). " +
			"No cambia nada: copiar se hace en la web."}
}

func (a *API) configCompare(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	from := r.URL.Query().Get("from")
	if from == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Di con qué organización comparar en «from».")
		return
	}
	svc := &copiarorg.Service{Q: a.d.Q, Authz: a.d.Authz, Accounts: a.d.Accounts, Tokens: a.d.Tokens}
	rep, err := svc.Compare(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, from, org)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, rep)
}

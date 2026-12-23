package api

// El resumen de cumplimiento de una organización (internal/accounts/cumplimiento.go). Solo lectura.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

func init() {
	docs["GET /api/v1/orgs/{org}/security-summary"] = opDoc{Tag: tOrgs, Summary: "Resumen de cumplimiento de la organización", Perm: authz.OrgSecurityRead, Resp: accounts.ComplianceSummary{},
		Desc: "Quién no tiene dos pasos ni passkey, qué llega escribiendo sin lista de proyectos y qué agentes no tienen responsable activo. Solo un dueño (con un token, el permiso se marca)."}
}

func (a *API) securitySummary(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	rep, err := a.d.Accounts.OrgCompliance(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, rep)
}

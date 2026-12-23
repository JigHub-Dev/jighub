package api

// Los topes propios de una cuenta (espacio y agentes) por la API: /api/v1/instance/accounts/{handle}/limits. Se leen y se
// vuelven al de la instalación; subirlos por encima es aflojar un tope y se hace en /admin/cuentas. Solo para quien
// administra la instalación.

import (
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const instanceAccountLimitsPath = "/api/v1/instance/accounts/{handle}/limits"

type accountStorageLimitJSON struct {
	BaseMB  int64 `json:"base_mb"`  // el de la instalación; 0: sin tope
	GrantMB int64 `json:"grant_mb"` // el propio de la cuenta; 0: ninguno
}

type accountAgentLimitJSON struct {
	Base   int `json:"base"`
	Grant  int `json:"grant"`
	Active int `json:"active"`
}

type accountLimitsJSON struct {
	Handle  string                  `json:"handle"`
	Storage accountStorageLimitJSON `json:"storage"`
	Agents  accountAgentLimitJSON   `json:"agents"`
}

func (a *API) registerAccountLimits() {
	a.handle("GET "+instanceAccountLimitsPath, a.need(a.accountLimitsGet))
	a.handle("DELETE "+instanceAccountLimitsPath+"/{limit}", a.need(a.accountLimitReset))
}

// accountLimitsOperator pasa a quien administra la instalación; con false ya respondió.
func (a *API) accountLimitsOperator(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "account-limits")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return a.accountsReady(w)
}

// accountLimitsView contesta los topes de la cuenta de la ruta.
func (a *API) accountLimitsView(w http.ResponseWriter, r *http.Request, c caller) {
	actor := c.actor
	actor.Token = nil // ya se miró arriba; accounts no deja leer esto con token
	who := accounts.Caller{Actor: actor, IP: c.ip}
	handle := strings.TrimPrefix(r.PathValue("handle"), "@")
	u, baseMB, grantMB, err := a.d.Accounts.AdminStorageLimit(r.Context(), who, handle)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	_, active, grant, err := a.d.Accounts.AdminAgentLimit(r.Context(), who, handle)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, accountLimitsJSON{Handle: u.Handle, Storage: accountStorageLimitJSON{BaseMB: baseMB, GrantMB: grantMB},
		Agents: accountAgentLimitJSON{Base: a.d.Accounts.AgentsPerPerson, Grant: grant, Active: active}})
}

func (a *API) accountLimitsGet(w http.ResponseWriter, r *http.Request, c caller) {
	if a.accountLimitsOperator(w, r, c, false) {
		a.accountLimitsView(w, r, c)
	}
}

func (a *API) accountLimitReset(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.accountLimitsOperator(w, r, c, true) {
		return
	}
	who := accounts.Caller{Actor: c.actor, IP: c.ip}
	handle := strings.TrimPrefix(r.PathValue("handle"), "@")
	var err error
	switch r.PathValue("limit") {
	case "storage":
		_, err = a.d.Accounts.AdminSetStorageLimit(r.Context(), who, handle, 0)
	case "agents":
		_, err = a.d.Accounts.AdminSetAgentLimit(r.Context(), who, handle, 0)
	default:
		fail(w, http.StatusNotFound, "not_found", "El tope es `storage` o `agents`.")
		return
	}
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	a.accountLimitsView(w, r, c)
}

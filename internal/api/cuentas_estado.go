package api

// Desactivar y reactivar una cuenta: POST /api/v1/instance/accounts/{handle}/disable y …/enable, lo mismo que los botones de
// Administración (internal/accounts/admin.go). Solo para la persona que la administra.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

func (a *API) registerAccountState() {
	a.handle("POST /api/v1/instance/accounts/{handle}/disable", a.need(a.accountSetDisabled(true)))
	a.handle("POST /api/v1/instance/accounts/{handle}/enable", a.need(a.accountSetDisabled(false)))
}

type accountStateJSON struct {
	Handle   string `json:"handle"`
	Disabled bool   `json:"disabled"`
}

func (a *API) accountSetDisabled(disabled bool) func(http.ResponseWriter, *http.Request, caller) {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		if !a.instanceOwner(r.Context(), c) {
			a.deny(w, r, c, authz.InstanceManage, "instance", "accounts")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !a.accountsReady(w) {
			return
		}
		u, err := a.d.Accounts.AdminSetDisabled(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, r.PathValue("handle"), disabled)
		if err != nil {
			a.failAccounts(w, err)
			return
		}
		ok(w, accountStateJSON{Handle: u.Handle, Disabled: u.DisabledAt.Valid})
	}
}

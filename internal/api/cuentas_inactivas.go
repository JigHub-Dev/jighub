package api

// Cuentas inactivas de la instalación: GET /api/v1/instance/inactive-accounts, POST …/disable y PUT …/policy, lo mismo que
// «jighub admin inactivas» (internal/accounts/inactivas.go). Solo para la persona que la administra.

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

func (a *API) registerInactiveAccounts() {
	a.handle("GET /api/v1/instance/inactive-accounts", a.need(a.inactiveAccounts))
	a.handle("POST /api/v1/instance/inactive-accounts/disable", a.need(a.inactiveAccountsDisable))
	a.handle("PUT /api/v1/instance/inactive-accounts/policy", a.need(a.inactiveAccountsPolicy))
}

type inactiveAccountJSON struct {
	Handle     string     `json:"handle"`
	LastActive *time.Time `json:"last_active,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	Kept       string     `json:"kept,omitempty"` // admin o sole_owner: no se desactiva en bloque
}

type inactiveAccountsJSON struct {
	Days     int                   `json:"days"`
	AutoDays int                   `json:"auto_days"` // 0: no se desactiva nada solo
	Accounts []inactiveAccountJSON `json:"accounts"`
}

type disableInactiveIn struct {
	Days    int      `json:"days"`
	Handles []string `json:"handles,omitempty"`
}

type disableInactiveJSON struct {
	Disabled []string              `json:"disabled"`
	Kept     []inactiveAccountJSON `json:"kept"`
	Failed   []string              `json:"failed"`
}

type inactivePolicyIn struct {
	Days *int `json:"days"`
}

type inactivePolicyJSON struct {
	AutoDays int `json:"auto_days"`
}

// inactiveReady pasa a quien administra la instalación; para escribir, además con un token que no sea solo de lectura.
func (a *API) inactiveReady(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "inactive-accounts")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return a.accountsReady(w)
}

func (a *API) inactiveAccounts(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.inactiveReady(w, r, c, false) {
		return
	}
	days := 0
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			fail(w, http.StatusBadRequest, "invalid_request", "`days` es un número de días.")
			return
		}
		days = n
	}
	list, used, auto, err := a.d.Accounts.InactiveAccounts(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, days)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := inactiveAccountsJSON{Days: used, AutoDays: auto, Accounts: []inactiveAccountJSON{}}
	for _, x := range list {
		out.Accounts = append(out.Accounts, inactiveAccountJSON{Handle: x.Usuario, LastActive: x.Actividad, CreatedAt: x.Alta, Kept: x.Motivo})
	}
	ok(w, out)
}

func (a *API) inactiveAccountsDisable(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.inactiveReady(w, r, c, true) {
		return
	}
	var in disableInactiveIn
	if !readStrict(w, r, &in) {
		return
	}
	run, err := a.d.Accounts.DisableInactive(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, in.Days, in.Handles)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := disableInactiveJSON{Disabled: run.Disabled, Kept: []inactiveAccountJSON{}, Failed: run.Failed}
	for _, x := range run.Kept {
		out.Kept = append(out.Kept, inactiveAccountJSON{Handle: x.Usuario, LastActive: x.Actividad, CreatedAt: x.Alta, Kept: x.Motivo})
	}
	ok(w, out)
}

func (a *API) inactiveAccountsPolicy(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.inactiveReady(w, r, c, true) {
		return
	}
	var in inactivePolicyIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.Days == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di `days`: 0 para apagarlo.")
		return
	}
	if err := a.d.Accounts.SetInactiveDays(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, *in.Days); err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, inactivePolicyJSON{AutoDays: *in.Days})
}

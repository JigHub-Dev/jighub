package api

// Revisión periódica de accesos (internal/accounts/revision_accesos.go): ver lo que lleva tiempo sin usarse y retirarlo.

import (
	"net/http"
	"strconv"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

type accessRemoveIn struct {
	// Keys son las `key` de la lista.
	Keys []string `json:"keys"`
	// Days, el mismo plazo con el que se pidió la lista (90 si no va).
	Days int `json:"days,omitempty"`
	// Confirm en falso solo dice qué se retiraría.
	Confirm bool `json:"confirm,omitempty"`
}

type accessRemoveJSON struct {
	Applied bool                    `json:"applied"`
	Results []accounts.ReviewResult `json:"results"`
}

type accessReminderJSON struct {
	Remind bool `json:"remind"`
}

// SetAccessReview pone los caminos de retirar que arma la web (credenciales de agentes, aplicaciones y runners).
func (a *API) SetAccessReview(tools func() accounts.ReviewTools) { a.reviewTools = tools }

func (a *API) registerAccessReview() {
	a.handle("GET /api/v1/orgs/{org}/access-review", a.need(a.accessReview))
	a.handle("POST /api/v1/orgs/{org}/access-review", a.need(a.accessReviewRemove))
	a.handle("PUT /api/v1/orgs/{org}/access-review/reminder", a.need(a.accessReviewReminder))
}

func (a *API) reviewingTools() accounts.ReviewTools {
	if a.reviewTools == nil {
		return accounts.ReviewTools{}
	}
	return a.reviewTools()
}

func (a *API) reviewedOrg(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, accounts.Caller, bool) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return org, accounts.Caller{}, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return org, accounts.Caller{Actor: c.actor, IP: c.ip}, true
}

func (a *API) accessReview(w http.ResponseWriter, r *http.Request, c caller) {
	org, who, good := a.reviewedOrg(w, r, c)
	if !good {
		return
	}
	days := 0
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			fail(w, http.StatusBadRequest, "bad_request", "days es un número de días.")
			return
		}
		days = n
	}
	rep, err := a.d.Accounts.Review(r.Context(), who, org, days, a.reviewingTools())
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, rep)
}

func (a *API) accessReviewRemove(w http.ResponseWriter, r *http.Request, c caller) {
	org, who, good := a.reviewedOrg(w, r, c)
	if !good {
		return
	}
	var in accessRemoveIn
	if !readStrict(w, r, &in) {
		return
	}
	results, err := a.d.Accounts.RemoveUnused(r.Context(), who, org, in.Days, in.Keys, in.Confirm, a.reviewingTools())
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, accessRemoveJSON{Applied: in.Confirm, Results: results})
}

func (a *API) accessReviewReminder(w http.ResponseWriter, r *http.Request, c caller) {
	org, who, good := a.reviewedOrg(w, r, c)
	if !good {
		return
	}
	var in accessReminderJSON
	if !readStrict(w, r, &in) {
		return
	}
	if err := a.d.Accounts.SetAccessReminder(r.Context(), who, org, in.Remind); err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, in)
}

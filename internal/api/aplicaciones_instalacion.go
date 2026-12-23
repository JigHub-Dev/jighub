package api

// La revisión del directorio de aplicaciones por la API: /api/v1/instance/app-reviews, lo mismo que /admin/aplicaciones
// (internal/oauthsrv/directorio.go). Solo para quien administra la instalación.

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const instanceAppsPath = "/api/v1/instance/app-reviews"

type appReviewJSON struct {
	ID          string            `json:"id"`
	ClientID    string            `json:"client_id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	HomepageURL string            `json:"homepage_url,omitempty"`
	Summary     string            `json:"summary"`
	Details     string            `json:"details"`
	HelpURL     string            `json:"help_url,omitempty"`
	PrivacyURL  string            `json:"privacy_url,omitempty"`
	Scopes      []string          `json:"scopes"`
	Reasons     map[string]string `json:"reasons"` // permiso: por qué lo pide
	Redirects   []string          `json:"redirect_uris"`
	Revision    int               `json:"revision"`
}

type appWithdrawnJSON struct {
	ID       string `json:"id"`
	ClientID string `json:"client_id"`
	Name     string `json:"name"`
	Reason   string `json:"reason"`
}

type appReviewsJSON struct {
	Pending   []appReviewJSON    `json:"pending"`
	Withdrawn []appWithdrawnJSON `json:"withdrawn"`
}

type appApproveIn struct {
	Revision int `json:"revision"`
}

type appRejectIn struct {
	Revision int    `json:"revision"`
	Note     string `json:"note"`
}

type appWithdrawIn struct {
	ClientID string `json:"client_id"`
	Reason   string `json:"reason"`
}

func (a *API) registerAppReviews() {
	a.handle("GET "+instanceAppsPath, a.need(a.appReviewsList))
	a.handle("POST "+instanceAppsPath+"/{id}/approve", a.need(a.appReviewApprove))
	a.handle("POST "+instanceAppsPath+"/{id}/reject", a.need(a.appReviewReject))
	a.handle("POST "+instanceAppsPath+"/{id}/restore", a.need(a.appReviewRestore))
	a.handle("POST "+instanceAppsPath+"/withdraw", a.need(a.appReviewWithdraw))
}

// appReviewer pasa a quien administra la instalación y devuelve con quién se llama al directorio, que no admite tokens (el
// suyo se miró aquí); con false ya respondió.
func (a *API) appReviewer(w http.ResponseWriter, r *http.Request, c caller, write bool) (accounts.Caller, bool) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "app-reviews")
		return accounts.Caller{}, false
	}
	actor := c.actor
	actor.Token = nil
	w.Header().Set("Cache-Control", "no-store")
	return accounts.Caller{Actor: actor, IP: c.ip}, a.appsReady(w)
}

func (a *API) appReviewsList(w http.ResponseWriter, r *http.Request, c caller) {
	who, allowed := a.appReviewer(w, r, c, false)
	if !allowed {
		return
	}
	queue, err := a.d.Apps.ReviewQueue(r.Context(), who)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	gone, err := a.d.Apps.WithdrawnApps(r.Context(), who)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := appReviewsJSON{Pending: []appReviewJSON{}, Withdrawn: []appWithdrawnJSON{}}
	for _, x := range queue {
		card := appReviewJSON{ID: x.AppID.String(), ClientID: x.ClientID, Name: x.Name, Description: x.Description, HomepageURL: x.HomepageURL,
			Summary: x.Summary, Details: x.Details, HelpURL: x.HelpURL, PrivacyURL: x.PrivacyURL, Scopes: []string{}, Reasons: map[string]string{},
			Redirects: []string{}, Revision: x.Revision}
		card.Scopes = append(card.Scopes, x.Scopes...)
		card.Redirects = append(card.Redirects, x.Redirects...)
		for k, v := range x.Reasons {
			card.Reasons[k] = v
		}
		out.Pending = append(out.Pending, card)
	}
	for _, x := range gone {
		out.Withdrawn = append(out.Withdrawn, appWithdrawnJSON{ID: x.AppID.String(), ClientID: x.ClientID, Name: x.Name, Reason: x.Reason})
	}
	ok(w, out)
}

// appReviewTarget lee el identificador de la ruta; con false ya respondió.
func appReviewTarget(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa aplicación en el directorio.")
		return id, false
	}
	return id, true
}

// appReviewDone contesta a una decisión.
func (a *API) appReviewDone(w http.ResponseWriter, err error) {
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) appReviewApprove(w http.ResponseWriter, r *http.Request, c caller) {
	who, allowed := a.appReviewer(w, r, c, true)
	if !allowed {
		return
	}
	id, found := appReviewTarget(w, r)
	var in appApproveIn
	if !found || !readStrict(w, r, &in) {
		return
	}
	a.appReviewDone(w, a.d.Apps.ApproveListing(r.Context(), who, id, in.Revision))
}

func (a *API) appReviewReject(w http.ResponseWriter, r *http.Request, c caller) {
	who, allowed := a.appReviewer(w, r, c, true)
	if !allowed {
		return
	}
	id, found := appReviewTarget(w, r)
	var in appRejectIn
	if !found || !readStrict(w, r, &in) {
		return
	}
	a.appReviewDone(w, a.d.Apps.RejectListing(r.Context(), who, id, in.Revision, in.Note))
}

func (a *API) appReviewRestore(w http.ResponseWriter, r *http.Request, c caller) {
	who, allowed := a.appReviewer(w, r, c, true)
	if !allowed {
		return
	}
	if id, found := appReviewTarget(w, r); found {
		a.appReviewDone(w, a.d.Apps.Restore(r.Context(), who, id))
	}
}

func (a *API) appReviewWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	who, allowed := a.appReviewer(w, r, c, true)
	if !allowed {
		return
	}
	var in appWithdrawIn
	if !readStrict(w, r, &in) {
		return
	}
	a.appReviewDone(w, a.d.Apps.Withdraw(r.Context(), who, in.ClientID, in.Reason))
}

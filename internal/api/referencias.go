package api

// Referencias automáticas (docs/diseno/referencias-automaticas.md). Las del proyecto: los permisos, los topes y qué vale los
// pone internal/accounts, el mismo camino que la web. Aquí se leen las de la organización; cambiarlas, con org.defaults, está en
// ajustes_org_escribir.go.

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
)

type autolinkJSON struct {
	ID          string `json:"id"`
	Prefix      string `json:"prefix"`
	URLTemplate string `json:"url_template"`
}

type autolinkIn struct {
	Prefix      string `json:"prefix"`
	URLTemplate string `json:"url_template"`
}

func (a *API) registerAutolinks() {
	a.handle("GET /api/v1/projects/{org}/{project}/autolinks", a.need(a.autolinkList))
	a.handle("POST /api/v1/projects/{org}/{project}/autolinks", a.need(a.autolinkCreate))
	a.handle("PATCH /api/v1/projects/{org}/{project}/autolinks/{id}", a.need(a.autolinkUpdate))
	a.handle("DELETE /api/v1/projects/{org}/{project}/autolinks/{id}", a.need(a.autolinkDelete))
	a.handle("GET /api/v1/orgs/{org}/autolinks", a.need(a.orgAutolinkList))
}

// orgAutolinkList es para quien es de la organización: a los demás no les existe.
func (a *API) orgAutolinkList(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Q.ListOrgAutolinks(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las referencias.")
		return
	}
	out := []autolinkJSON{}
	for _, l := range rows {
		out = append(out, autolinkJSON{ID: l.ID.String(), Prefix: l.Prefix, URLTemplate: l.UrlTemplate})
	}
	if pg, good := paginate(w, r, out, func(v autolinkJSON) string { return v.Prefix }, ascKey); good {
		ok(w, pg)
	}
}

func (a *API) autolinkUpdate(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa referencia.")
		return
	}
	var in autolinkIn
	if !readJSON(w, r, &in) {
		return
	}
	l, err := a.d.Accounts.UpdateProjectAutolink(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, id, in.Prefix, in.URLTemplate)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, autolinkJSON{ID: l.ID.String(), Prefix: l.Prefix, URLTemplate: l.UrlTemplate})
}

func (a *API) autolinkList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	rows, err := a.d.Accounts.ProjectAutolinks(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := []autolinkJSON{}
	for _, l := range rows {
		out = append(out, autolinkJSON{ID: l.ID.String(), Prefix: l.Prefix, URLTemplate: l.UrlTemplate})
	}
	if pg, good := paginate(w, r, out, func(v autolinkJSON) string { return v.Prefix }, ascKey); good {
		ok(w, pg)
	}
}

func (a *API) autolinkCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	var in autolinkIn
	if !readJSON(w, r, &in) {
		return
	}
	l, err := a.d.Accounts.AddProjectAutolink(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, in.Prefix, in.URLTemplate)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(autolinkJSON{ID: l.ID.String(), Prefix: l.Prefix, URLTemplate: l.UrlTemplate})
}

func (a *API) autolinkDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa referencia.")
		return
	}
	if err := a.d.Accounts.RemoveProjectAutolink(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, id); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

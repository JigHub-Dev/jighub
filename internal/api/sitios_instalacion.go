package api

// Los sitios web de todos los proyectos por la API: /api/v1/instance/sites, lo mismo que /admin/sitios. Apagar uno deja de
// publicarlo y su proyecto no puede volver a encenderlo hasta que se permita. Solo para quien administra la instalación.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

const (
	instanceSitesPath     = "/api/v1/instance/sites"
	instanceSiteBlockPath = instanceSitesPath + "/{org}/{project}/block"
	instanceSitesPageSize = 50
)

type instanceSiteJSON struct {
	Project       string     `json:"project"` // organización/proyecto
	URL           string     `json:"url,omitempty"`
	Enabled       bool       `json:"enabled"`
	EnabledBy     string     `json:"enabled_by,omitempty"`
	BlockedAt     *time.Time `json:"blocked_at,omitempty"`
	BlockedReason string     `json:"blocked_reason,omitempty"`
}

type instanceSitesJSON struct {
	Sites []instanceSiteJSON `json:"sites"`
	Page  int                `json:"page"`
	More  bool               `json:"more"`
}

type instanceSiteBlockIn struct {
	Reason string `json:"reason"`
}

func (a *API) registerInstanceSites() {
	a.handle("GET "+instanceSitesPath, a.need(a.instanceSitesList))
	a.handle("POST "+instanceSiteBlockPath, a.need(a.instanceSiteBlock))
	a.handle("DELETE "+instanceSiteBlockPath, a.need(a.instanceSiteUnblock))
}

// instanceSitesOperator pasa a quien administra la instalación; con false ya respondió.
func (a *API) instanceSitesOperator(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "sites")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return !write || a.accountsReady(w)
}

func (a *API) instanceSitesList(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceSitesOperator(w, r, c, false) {
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = min(max(page, 1), 10000)
	rows, err := a.d.Q.ListProjectSites(r.Context(), store.ListProjectSitesParams{PageSize: instanceSitesPageSize + 1,
		Skip: int32((page - 1) * instanceSitesPageSize)})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los sitios.")
		return
	}
	out := instanceSitesJSON{Sites: []instanceSiteJSON{}, Page: page}
	if len(rows) > instanceSitesPageSize {
		out.More, rows = true, rows[:instanceSitesPageSize]
	}
	for _, row := range rows {
		x := instanceSiteJSON{Project: row.OrgSlug + "/" + row.ProjectSlug, Enabled: row.Enabled, EnabledBy: row.EnabledByHandle,
			BlockedReason: row.BlockedReason}
		if a.sites.URL != nil {
			x.URL = a.sites.URL(row.Label)
		}
		if row.BlockedAt.Valid {
			at := row.BlockedAt.Time.UTC()
			x.BlockedAt = &at
		}
		out.Sites = append(out.Sites, x)
	}
	ok(w, out)
}

// instanceSiteTarget lee la organización y el proyecto de la ruta; con false ya respondió.
func (a *API) instanceSiteTarget(w http.ResponseWriter, r *http.Request) (store.Organization, store.Project, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	var p store.Project
	if err == nil {
		p, err = a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, http.StatusNotFound, "not_found", "Ese proyecto no existe.")
		return org, p, false
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el proyecto.")
		return org, p, false
	}
	return org, p, true
}

func (a *API) instanceSiteBlock(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceSitesOperator(w, r, c, true) {
		return
	}
	var in instanceSiteBlockIn
	if !readStrict(w, r, &in) {
		return
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" || len(reason) > 500 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Escribe en `reason` el motivo del apagado, hasta 500 caracteres.")
		return
	}
	org, p, found := a.instanceSiteTarget(w, r)
	if !found {
		return
	}
	n, err := a.d.Q.BlockProjectSite(r.Context(), store.BlockProjectSiteParams{BlockedBy: &c.actor.ID, BlockedReason: reason, ProjectID: p.ID})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo apagar el sitio.")
		return
	}
	if n == 0 {
		fail(w, http.StatusConflict, "conflict", "Ese proyecto no tiene ningún sitio que apagar, o ya estaba apagado por la administración.")
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: "site.block", ResourceKind: "project",
		ResourceID: p.ID.String(), IP: c.ip, Detail: map[string]any{"motivo": reason, "origen": "api"}}.By(c.actor))
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) instanceSiteUnblock(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceSitesOperator(w, r, c, true) {
		return
	}
	org, p, found := a.instanceSiteTarget(w, r)
	if !found {
		return
	}
	n, err := a.d.Q.UnblockProjectSite(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo permitir el sitio.")
		return
	}
	if n > 0 {
		a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: "site.unblock", ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.ip, Detail: map[string]any{"origen": "api"}}.By(c.actor))
	}
	w.WriteHeader(http.StatusNoContent)
}

package api

// El sitio web de un proyecto por la API (docs/diseno/SITIOS.md): leerlo, cambiar uno ya encendido y apagarlo. Encenderlo es de
// la web. Las rutas las registra SetSites, que solo se llama con JIGHUB_SITES_DOMAIN: sin él no existen.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/sites"
	"jighub/internal/store"
)

// SiteTools es lo que la API de sitios toma de la web, que es quien sabe servirlos.
type SiteTools struct {
	URL       func(label string) string
	Withdrawn func(ctx context.Context, p store.Project) (bool, error)
	// FolderCheck dice si en la punta del tronco folder no es una carpeta, y en qué @N miró.
	FolderCheck func(ctx context.Context, p store.Project, folder string) (at uint64, missing bool, err error)
}

// SetSites registra las rutas de sitios.
func (a *API) SetSites(t SiteTools) {
	a.sites = t
	b := "/api/v1/projects/{org}/{project}/site"
	a.handle("GET "+b, a.need(a.siteGet))
	a.handle("PUT "+b, a.need(a.sitePut))
	a.handle("DELETE "+b, a.need(a.siteDelete))
}

type siteJSON struct {
	Enabled       bool       `json:"enabled"`
	URL           string     `json:"url"`
	Folder        string     `json:"folder"`
	Publish       string     `json:"publish"` // tronco | verde
	EnabledAt     *time.Time `json:"enabled_at"`
	Blocked       bool       `json:"blocked"` // lo apagó la administración de la instalación
	BlockedReason string     `json:"blocked_reason,omitempty"`
	Withdrawn     bool       `json:"withdrawn"` // el proyecto está retirado y no se sirve
}

type siteIn struct {
	Folder  *string `json:"folder,omitempty"`
	Publish *string `json:"publish,omitempty"` // tronco | verde
}

// siteProject resuelve el proyecto y pide el permiso de ajustes, que es el de toda esta familia de rutas.
func (a *API) siteProject(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, _, found := a.projectFor(w, r, c)
	if !found {
		return org, p, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return org, p, false
	}
	return org, p, true
}

// siteRow lee la fila; sin ella, la de un sitio que nunca se encendió.
func (a *API) siteRow(w http.ResponseWriter, r *http.Request, p store.Project) (store.ProjectSite, bool) {
	row, err := a.d.Q.GetProjectSite(r.Context(), p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ProjectSite{ProjectID: p.ID, Mode: sites.ModeGreen}, true
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el sitio.")
		return row, false
	}
	return row, true
}

func (a *API) siteOut(w http.ResponseWriter, r *http.Request, org store.Organization, p store.Project, row store.ProjectSite) {
	withdrawn, err := a.sites.Withdrawn(r.Context(), p)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar el estado del proyecto.")
		return
	}
	out := siteJSON{Enabled: row.Enabled, URL: a.sites.URL(sites.Label(org.Slug, p.Slug, p.ID)), Folder: row.Folder, Publish: row.Mode,
		Blocked: row.BlockedAt.Valid, BlockedReason: row.BlockedReason, Withdrawn: withdrawn}
	if row.Enabled && row.EnabledAt.Valid {
		out.EnabledAt = &row.EnabledAt.Time
	}
	ok(w, out)
}

func (a *API) siteGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, allowed := a.siteProject(w, r, c)
	if !allowed {
		return
	}
	if row, read := a.siteRow(w, r, p); read {
		a.siteOut(w, r, org, p, row)
	}
}

// sitePut cambia la carpeta o el modo de un sitio encendido. Solo una persona, como en la web.
func (a *API) sitePut(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, allowed := a.siteProject(w, r, c)
	if !allowed {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "El sitio lo cambia una persona, no un agente.")
		return
	}
	var in siteIn
	if !readJSON(w, r, &in) {
		return
	}
	row, read := a.siteRow(w, r, p)
	if !read {
		return
	}
	switch {
	case row.BlockedAt.Valid:
		fail(w, http.StatusForbidden, "site_blocked", "La administración de la instalación apagó este sitio.")
		return
	case !row.Enabled:
		fail(w, http.StatusForbidden, "web_only", "El sitio se enciende en la web, en Ajustes → Sitio.")
		return
	}
	mode, folder := row.Mode, row.Folder
	if in.Publish != nil {
		mode = *in.Publish
	}
	if mode != sites.ModeTrunk && mode != sites.ModeGreen {
		fail(w, http.StatusUnprocessableEntity, "invalid", "`publish` es `tronco` o `verde`.")
		return
	}
	if in.Folder != nil {
		clean, err := sites.CleanFolder(*in.Folder)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		if clean != folder {
			at, missing, err := a.sites.FolderCheck(r.Context(), p, clean)
			if err != nil {
				a.failJD(w, err)
				return
			}
			if missing {
				fail(w, http.StatusUnprocessableEntity, "invalid", fmt.Sprintf("No hay ninguna carpeta así en la punta del tronco (@%d).", at))
				return
			}
		}
		folder = clean
	}
	saved, err := a.d.Q.UpdateProjectSite(r.Context(), store.UpdateProjectSiteParams{ProjectID: p.ID, Label: sites.Label(org.Slug, p.Slug, p.ID),
		Folder: folder, Mode: mode})
	if errors.Is(err, pgx.ErrNoRows) { // lo apagaron mientras tanto
		fail(w, http.StatusForbidden, "web_only", "El sitio se apagó mientras se cambiaba. Se enciende en la web, en Ajustes → Sitio.")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar el sitio.")
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: "site.update", ResourceKind: "project",
		ResourceID: p.ID.String(), IP: c.ip, Detail: map[string]any{"carpeta": folder, "publicar": mode, "origen": "api"}}.By(c.actor))
	a.siteOut(w, r, org, p, saved)
}

func (a *API) siteDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, allowed := a.siteProject(w, r, c)
	if !allowed {
		return
	}
	n, err := a.d.Q.DisableProjectSite(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo apagar el sitio.")
		return
	}
	if n > 0 {
		a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: "site.disable", ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.ip, Detail: map[string]any{"origen": "api"}}.By(c.actor))
	}
	w.WriteHeader(http.StatusNoContent)
}

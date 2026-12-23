package api

// Ajustes de una organización para sus proyectos nuevos (docs/diseno/ajustes-de-proyectos-nuevos.md). Cambiarlos está en
// ajustes_org_escribir.go.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/labels"
)

type newProjectSettingsJSON struct {
	// Visibility es private, internal o public: la que se propone. Vacía, no hay ninguna puesta.
	Visibility string `json:"visibility"`
	// Labels son las etiquetas con las que nace cada proyecto. Vacías, las de fábrica.
	Labels []labels.Input `json:"labels"`
	// SectionsOff son las secciones que nacen apagadas: issues, wiki y discussions.
	SectionsOff []string `json:"sections_off"`
}

func (a *API) registerNewProjects() {
	a.handle("GET /api/v1/orgs/{org}/new-projects", a.need(a.newProjectSettings))
	a.registerOrgDefaults() // ajustes_org_escribir.go
	a.registerOrgPageEdit() // org_pagina_editar.go
	a.registerOrgLeave()    // org_salir.go
	a.registerOrgCreate()   // org_crear.go
	a.registerOrgImage()    // org_imagen.go
	a.registerOrgDuties()   // org_cargos.go
}

func init() {
	docs["GET /api/v1/orgs/{org}/new-projects"] = opDoc{Tag: tOrgs, Summary: "Con qué nacen los proyectos nuevos", Perm: authz.OrgRead, Resp: newProjectSettingsJSON{},
		Desc: "Para dueños, o un token con `org.defaults`. La visibilidad que se propone, las etiquetas y las secciones que nacen apagadas."}
}

func (a *API) newProjectSettings(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	if !a.d.Accounts.OwnsOrg(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org) && !a.mayOrgDefaults(r, c, org) {
		a.deny(w, r, c, authz.OrgSettings, "org", org.Slug)
		return
	}
	d, err := accounts.NewProjectDefaultsOfOrg(r.Context(), a.d.Q, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	out := newProjectSettingsJSON{Visibility: d.Visibility, Labels: d.Labels, SectionsOff: sectionKeys(d.SectionsOff)}
	if out.Labels == nil {
		out.Labels = []labels.Input{}
	}
	ok(w, out)
}

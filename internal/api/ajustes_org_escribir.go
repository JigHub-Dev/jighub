package api

// Cambiar por la API lo que una organización pone a sus proyectos (con qué nacen, referencias automáticas y de qué proyecto
// salen sus discusiones), con org.defaults marcado. Las reglas son las de la web (internal/accounts).

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/labels"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

// newProjectSettingsIn cambia solo lo que viene.
type newProjectSettingsIn struct {
	Visibility  *string         `json:"visibility,omitempty"`
	Labels      *[]labels.Input `json:"labels,omitempty"`
	SectionsOff *[]string       `json:"sections_off,omitempty"`
}

type discussionsProjectIn struct {
	// Project es el nombre corto de un proyecto de la organización; vacío, deja de haber discusiones de la organización.
	Project string `json:"project"`
}

func (a *API) registerOrgDefaults() {
	a.handle("PUT /api/v1/orgs/{org}/new-projects", a.need(a.newProjectSettingsSet))
	a.handle("POST /api/v1/orgs/{org}/autolinks", a.need(a.orgAutolinkCreate))
	a.handle("PATCH /api/v1/orgs/{org}/autolinks/{id}", a.need(a.orgAutolinkUpdate))
	a.handle("DELETE /api/v1/orgs/{org}/autolinks/{id}", a.need(a.orgAutolinkDelete))
	a.handle("PUT /api/v1/orgs/{org}/discussions-project", a.need(a.orgDiscussionsSet))
}

func init() {
	const who = "Pide `org.defaults` marcado (token personal, sesión de `jh` o token de un agente cuyo responsable sea dueño) y sin recortar a proyectos."
	docs["PUT /api/v1/orgs/{org}/new-projects"] = opDoc{Tag: tOrgs, Summary: "Cambiar con qué nacen los proyectos nuevos", Perm: authz.OrgDefaults, Body: newProjectSettingsIn{}, Resp: newProjectSettingsJSON{},
		Desc: "Solo cambia lo que viene. Con un token no se puede proponer una visibilidad más abierta que la que ya hay. " + who}
	docs["POST /api/v1/orgs/{org}/autolinks"] = opDoc{Tag: tOrgs, Summary: "Añadir una referencia automática de la organización", Perm: authz.OrgDefaults, Body: autolinkIn{}, Resp: autolinkJSON{}, Status: 201, Desc: who}
	docs["PATCH /api/v1/orgs/{org}/autolinks/{id}"] = opDoc{Tag: tOrgs, Summary: "Cambiar una referencia automática de la organización", Perm: authz.OrgDefaults, Body: autolinkIn{}, Resp: autolinkJSON{}, Desc: who}
	docs["DELETE /api/v1/orgs/{org}/autolinks/{id}"] = opDoc{Tag: tOrgs, Summary: "Quitar una referencia automática de la organización", Perm: authz.OrgDefaults, NoContent: true, Desc: who}
	docs["PUT /api/v1/orgs/{org}/discussions-project"] = opDoc{Tag: tOrgs, Summary: "Elegir de qué proyecto salen las discusiones de la organización", Perm: authz.OrgDefaults, Body: discussionsProjectIn{}, Resp: discussionsProjectIn{},
		Desc: "`project` vacío las quita. Las categorías son las de ese proyecto. " + who}
}

// mayOrgDefaults dice si la credencial puede cambiar (y leer) esos ajustes. accounts lo vuelve a mirar al escribir.
func (a *API) mayOrgDefaults(r *http.Request, c caller, org store.Organization) bool {
	return c.actor.Token != nil && !c.actor.Token.ProjectBounded(org.ID) && a.d.Authz.Can(r.Context(), c.actor, authz.OrgDefaults, authz.OrgRes(org.ID))
}

func (a *API) orgForDefaults(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return org, false
	}
	if err == nil {
		if a.mayOrgDefaults(r, c, org) {
			return org, a.accountsReady(w)
		}
		if role, rerr := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID); rerr == nil && role != authz.RoleNone {
			a.deny(w, r, c, authz.OrgDefaults, "org", org.Slug)
			return org, false
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
	return org, false
}

func (a *API) newProjectSettingsSet(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForDefaults(w, r, c)
	if !good {
		return
	}
	var in newProjectSettingsIn
	if !readJSON(w, r, &in) {
		return
	}
	d, err := accounts.NewProjectDefaultsOfOrg(r.Context(), a.d.Q, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	if in.Visibility != nil {
		d.Visibility = *in.Visibility
	}
	if in.Labels != nil {
		d.Labels = *in.Labels
	}
	if in.SectionsOff != nil {
		d.SectionsOff = nil
		for _, key := range *in.SectionsOff {
			x := secciones.Section(key)
			if key == "discussions" {
				x = secciones.Discussions
			}
			d.SectionsOff = append(d.SectionsOff, x)
		}
	}
	if err := a.d.Accounts.SetNewProjectDefaults(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, d); err != nil {
		a.failAccounts(w, err)
		return
	}
	if d, err = accounts.NewProjectDefaultsOfOrg(r.Context(), a.d.Q, org.ID); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	out := newProjectSettingsJSON{Visibility: d.Visibility, Labels: d.Labels, SectionsOff: sectionKeys(d.SectionsOff)}
	if out.Labels == nil {
		out.Labels = []labels.Input{}
	}
	ok(w, out)
}

// orgAutolink busca la referencia recién escrita: el servicio no la devuelve.
func (a *API) orgAutolink(w http.ResponseWriter, r *http.Request, org store.Organization, match func(store.ListOrgAutolinksRow) bool, status int) {
	rows, err := a.d.Q.ListOrgAutolinks(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las referencias.")
		return
	}
	for _, l := range rows {
		if match(l) {
			out := autolinkJSON{ID: l.ID.String(), Prefix: l.Prefix, URLTemplate: l.UrlTemplate}
			if status == http.StatusCreated {
				created(w, out)
				return
			}
			ok(w, out)
			return
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa referencia.")
}

func (a *API) orgAutolinkCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForDefaults(w, r, c)
	if !good {
		return
	}
	var in autolinkIn
	if !readJSON(w, r, &in) {
		return
	}
	if err := a.d.Accounts.AddOrgAutolink(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, in.Prefix, in.URLTemplate); err != nil {
		a.failAccounts(w, err)
		return
	}
	prefix := strings.TrimSpace(in.Prefix)
	a.orgAutolink(w, r, org, func(l store.ListOrgAutolinksRow) bool { return l.Prefix == prefix }, http.StatusCreated)
}

func (a *API) orgAutolinkUpdate(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForDefaults(w, r, c)
	if !good {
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
	if err := a.d.Accounts.UpdateOrgAutolink(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, id, in.Prefix, in.URLTemplate); err != nil {
		a.failAccounts(w, err)
		return
	}
	a.orgAutolink(w, r, org, func(l store.ListOrgAutolinksRow) bool { return l.ID == id }, http.StatusOK)
}

func (a *API) orgAutolinkDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForDefaults(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa referencia.")
		return
	}
	if err := a.d.Accounts.RemoveOrgAutolink(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, id); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) orgDiscussionsSet(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForDefaults(w, r, c)
	if !good {
		return
	}
	var in discussionsProjectIn
	if !readJSON(w, r, &in) {
		return
	}
	var project *uuid.UUID
	if in.Project = strings.TrimSpace(in.Project); in.Project != "" {
		p, err := a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: in.Project})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el proyecto.")
			return
		}
		// Lo que la cuenta no puede leer no se elige ni se confirma que exista.
		who := c.actor
		who.Token = nil // el token trae org.defaults, no project.read: cuenta el acceso de la cuenta
		if err != nil || !a.d.Authz.Can(r.Context(), who, authz.ProjectRead, authz.ProjectRes(p)) {
			fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto en la organización.")
			return
		}
		project = &p.ID
	}
	if err := a.d.Accounts.SetOrgDiscussions(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, project); err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, in)
}

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/tope"
)

// Mutaciones de proyectos en /api/v1 sobre internal/accounts: crear un proyecto, cambiar su nombre y descripción y leer quién
// tiene acceso. Todo lo que decide permisos (acceso, visibilidad, borrado, miembros) queda fuera a propósito: son acciones de
// personas con sesión y no pueden ir en un token (authz.TokenGrantable), así que no hay ruta que las ofrezca (docs/API.md).

func (a *API) registerAccounts() {
	a.handle("POST /api/v1/orgs/{org}/projects", a.need(a.projectCreate))
	a.handle("PATCH /api/v1/projects/{org}/{project}", a.need(a.projectPatch))
	a.handle("GET /api/v1/projects/{org}/{project}/access", a.need(a.projectAccess))
}

type projectCreateIn struct {
	Slug        string `json:"slug,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	JigProject  string `json:"jig_project,omitempty"`
}

type projectPatchIn struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	// Sections enciende o apaga secciones; lo que no se diga queda como está. Lo cambia una persona.
	Sections *sectionsPatchIn `json:"sections,omitempty"`
}

type sectionsPatchIn struct {
	Issues      *bool `json:"issues,omitempty"`
	Wiki        *bool `json:"wiki,omitempty"`
	Discussions *bool `json:"discussions,omitempty"`
}

type accessJSON struct {
	Kind        string    `json:"kind"` // user | team
	Handle      string    `json:"handle"`
	DisplayName string    `json:"display_name"`
	AccountKind string    `json:"account_kind,omitempty"` // person | agent, solo si kind es user
	Role        string    `json:"role"`
	GrantedAt   time.Time `json:"granted_at"`
	// ExpiresAt es cuándo caduca el acceso; no sale si no caduca.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// readStrict lee el cuerpo y rechaza los campos que la ruta no acepta: lo que decide permisos no se cuela por aquí.
func readStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if field, found := strings.CutPrefix(err.Error(), "json: unknown field "); found {
			msg := "El campo " + field + " no se acepta en esta ruta."
			if field == `"visibility"` {
				msg = "La visibilidad no se fija por la API: el proyecto nace privado y una persona la cambia desde la web."
			}
			fail(w, http.StatusBadRequest, "invalid_request", msg)
			return false
		}
		fail(w, http.StatusBadRequest, "invalid_request", "El cuerpo debe ser JSON válido.")
		return false
	}
	return true
}

// failAccounts traduce un error de internal/accounts al código HTTP que corresponde.
func (a *API) failAccounts(w http.ResponseWriter, err error) {
	var ae *accounts.Error
	if !errors.As(err, &ae) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
		return
	}
	switch ae.Kind {
	case accounts.KindForbidden:
		fail(w, http.StatusForbidden, "forbidden", ae.Msg)
	case accounts.KindConflict:
		fail(w, http.StatusConflict, "conflict", ae.Msg)
	case accounts.KindNotFound:
		fail(w, http.StatusNotFound, "not_found", ae.Msg)
	case accounts.KindRate:
		tope.SetRetryAfter(w.Header(), ae.Retry)
		fail(w, http.StatusTooManyRequests, "rate_limited", ae.Msg)
	case accounts.KindQuota:
		fail(w, http.StatusPaymentRequired, "quota_exceeded", ae.Msg) // un cupo del plan no se libera esperando: sin Retry-After
	default:
		fail(w, http.StatusBadRequest, "invalid_request", ae.Msg)
	}
}

func (a *API) accountsReady(w http.ResponseWriter) bool {
	if a.d.Accounts == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no ofrece esta operación por la API.")
		return false
	}
	return true
}

// projectCreate registra en la organización un proyecto que ya existe en jig. Nace siempre privado. Pide org.project.create
// y, como en la web, ser de la administración de la instalación.
func (a *API) projectCreate(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) && !a.d.Authz.Can(ctx, c.actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	if !a.d.Authz.Can(ctx, c.actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		a.deny(w, r, c, authz.OrgProjectCreate, "org", org.Slug)
		return
	}
	if !a.accountsReady(w) {
		return
	}
	var in projectCreateIn
	if !readStrict(w, r, &in) {
		return
	}
	if !c.actor.Admin { // antes de preguntar a jig: ni siquiera se dice qué nombres existen
		fail(w, http.StatusForbidden, "forbidden", accounts.RegisterOnlyAdmin)
		return
	}
	jig := strings.TrimSpace(in.JigProject)
	if jig == "" {
		jig = strings.ToLower(strings.TrimSpace(in.Slug))
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "jigd no está conectado.")
		return
	}
	names, err := a.t.JD.Projects(ctx)
	if err != nil {
		a.failJD(w, err)
		return
	}
	found := false
	for _, n := range names {
		found = found || n == jig
	}
	if !found {
		fail(w, http.StatusBadRequest, "invalid_request", "Ese proyecto de jig no existe en jigd.")
		return
	}
	slug := in.Slug
	if strings.TrimSpace(slug) == "" {
		slug = jig
	}
	p, err := a.d.Accounts.CreateProject(ctx, accounts.Caller{Actor: c.actor, IP: c.ip}, org, slug, in.Name, in.Description, jig, authz.VisPrivate)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.projectView(ctx, c, org, p, true))
}

// projectPatch cambia el nombre, la descripción y las secciones encendidas (project.settings). La visibilidad y el borrado no
// están aquí.
func (a *API) projectPatch(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	if !a.accountsReady(w) {
		return
	}
	var in projectPatchIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.Sections != nil { // primero: es lo único que puede negarse a un agente
		issuesOn, wikiOn, discussionsOn := !p.IssuesOff, !p.WikiOff, p.DiscussionsOn
		if v := in.Sections.Issues; v != nil {
			issuesOn = *v
		}
		if v := in.Sections.Wiki; v != nil {
			wikiOn = *v
		}
		if v := in.Sections.Discussions; v != nil {
			discussionsOn = *v
		}
		out, err := a.d.Accounts.SetProjectSections(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, issuesOn, wikiOn, discussionsOn)
		if err != nil {
			a.failAccounts(w, err)
			return
		}
		p = out
		if in.Name == nil && in.Description == nil {
			ok(w, a.projectView(r.Context(), c, org, p, true))
			return
		}
	}
	name, desc := p.Name, p.Description
	if in.Name != nil {
		name = *in.Name
	}
	if in.Description != nil {
		desc = *in.Description
	}
	out, err := a.d.Accounts.UpdateProject(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, name, desc)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, a.projectView(r.Context(), c, org, out, true))
}

// projectAccess lista los accesos directos del proyecto (personas, agentes y equipos con su rol). Solo lectura.
func (a *API) projectAccess(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	rows, err := a.d.Q.ListProjectRoles(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los accesos.")
		return
	}
	out := []accessJSON{}
	for _, row := range rows {
		j := accessJSON{Role: row.Role, GrantedAt: row.CreatedAt.Time}
		if row.ExpiresAt.Valid {
			at := row.ExpiresAt.Time.UTC()
			j.ExpiresAt = &at
		}
		if row.TeamID != nil {
			j.Kind, j.Handle, j.DisplayName = "team", row.TeamSlug, row.TeamName
		} else {
			j.Kind, j.Handle, j.DisplayName, j.AccountKind = "user", row.UserHandle, row.UserName, row.UserKind
		}
		out = append(out, j)
	}
	sort.SliceStable(out, func(i, k int) bool { return accessKey(out[i]) < accessKey(out[k]) })
	if pg, good := paginate(w, r, out, accessKey, ascKey); good {
		ok(w, pg)
	}
}

func accessKey(j accessJSON) string { return j.Kind + ":" + j.Handle }

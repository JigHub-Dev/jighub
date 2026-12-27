package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/tope"
)

// Mutaciones de proyectos en /api/v1 sobre internal/accounts: crear un proyecto, cambiar su nombre y descripción y leer quién
// tiene acceso. Todo lo que decide permisos (acceso, borrado, miembros) queda fuera a propósito: son acciones de personas con
// sesión y no pueden ir en un token (authz.TokenGrantable), así que no hay ruta que las ofrezca (docs/API.md). La visibilidad
// va aparte (proyectos_visibilidad.go).

func (a *API) registerAccounts() {
	a.handle("POST /api/v1/orgs/{org}/projects", a.need(a.projectCreate))
	a.handle("PATCH /api/v1/projects/{org}/{project}", a.need(a.projectPatch))
	a.handle(visibilityRoute, a.need(a.projectVisibility))
	a.registerProjectImage()
	for _, base := range []string{orgLinksRoute, projectLinksRoute} {
		a.handle("POST "+base, a.need(a.inviteLinkCreate))
		a.handle("GET "+base, a.need(a.inviteLinkList))
		a.handle("DELETE "+base+"/{id}", a.need(a.inviteLinkRevoke))
	}
	a.registerArchive()
	a.handle(renameRoute, a.need(a.projectRename))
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
	// Sections enciende o apaga secciones; lo que no se diga queda como está. A un agente le pide project.sections.
	Sections *sectionsPatchIn `json:"sections,omitempty"`
}

type sectionsPatchIn struct {
	Issues      *bool `json:"issues,omitempty"`
	Wiki        *bool `json:"wiki,omitempty"`
	Discussions *bool `json:"discussions,omitempty"`
	// Solo lectura: la sección se ve y no se escribe.
	WikiReadOnly        *bool `json:"wiki_read_only,omitempty"`
	DiscussionsReadOnly *bool `json:"discussions_read_only,omitempty"`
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
	// CustomRole es el nombre del rol propio puesto encima de Role (docs/diseno/roles-propios.md).
	CustomRole string `json:"custom_role,omitempty"`
}

// readStrict lee el cuerpo y rechaza los campos que la ruta no acepta: lo que decide permisos no se cuela por aquí.
func readStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRules{max: 64 << 10, strict: true, unknown: map[string]bodyHint{
		"visibility": {"invalid_request", "La visibilidad no va en esta ruta: el proyecto nace privado y se cambia con PUT …/visibility."},
	}})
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
		failField(w, http.StatusBadRequest, "invalid_request", ae.Msg, err)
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
	if sinLeer(w, r, err) {
		return
	}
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
		msg := accounts.RegisterOnlyAdmin
		if c.actor.Unmarked {
			msg += " " + authz.NeedsAdminMark
		}
		// Quien quería un proyecto nuevo no tiene que registrar nada.
		msg += " Un proyecto nuevo no hace falta registrarlo: créalo vacío con POST /api/v1/orgs/" + org.Slug + "/projects/empty (en MCP, create_project; en jh, «jh proyecto crear " +
			org.Slug + "/nombre»), con el permiso project.create."
		fail(w, http.StatusForbidden, "forbidden", msg)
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
		failDetails(w, http.StatusBadRequest, "invalid_request", "Ese proyecto de jig no existe en jigd.",
			campoerr.Dato{Field: "jig_project", Expected: "un proyecto que exista en jigd"})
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
	if in.Sections != nil && in.Name != nil { // antes de cambiar nada
		if err := a.d.Accounts.CheckProjectName(r.Context(), p, *in.Name); err != nil {
			a.failAccounts(w, err)
			return
		}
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
		wikiRO, discussionsRO := p.WikiReadOnly, p.DiscussionsReadOnly
		if v := in.Sections.WikiReadOnly; v != nil {
			wikiRO = *v
		}
		if v := in.Sections.DiscussionsReadOnly; v != nil {
			discussionsRO = *v
		}
		out, err := a.d.Accounts.SaveProjectSections(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, issuesOn, wikiOn, discussionsOn, wikiRO, discussionsRO)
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
	custom, err := a.d.Q.ListProjectCustomRoles(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los accesos.")
		return
	}
	named := map[uuid.UUID]string{}
	for _, x := range custom {
		named[x.AccessID] = x.Name
	}
	out := []accessJSON{}
	for _, row := range rows {
		j := accessJSON{Role: row.Role, GrantedAt: row.CreatedAt.Time, CustomRole: named[row.ID]}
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

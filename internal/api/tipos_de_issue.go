package api

// Los tipos de issue de una organización (internal/issues/tipos.go), los mismos que en `/orgs/{org}/tipos-de-issue`. En la web
// pide ser dueño (org.settings); con un token, org.issue_types marcado.

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

const issueTypesPath = "/api/v1/orgs/{org}/issue-types"

type orgIssueTypeJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Color  string `json:"color"`
	Issues int    `json:"issues"`        // cuántos issues lo tienen
	URL    string `json:"url,omitempty"` // la página web; va al crearlo
}

type orgIssueTypeIn struct {
	Name  *string `json:"name,omitempty"`
	Color *string `json:"color,omitempty"`
}

type orgIssueTypeRemovedJSON struct {
	Removed bool   `json:"removed"`
	Name    string `json:"name"`
	Issues  int    `json:"issues"`
}

func init() {
	const who = "Pide `org.issue_types` marcado (token personal, sesión de `jh` o token de un agente cuyo responsable sea dueño) y sin recortar a proyectos."
	docs["GET "+issueTypesPath] = opDoc{Tag: tOrgs, Summary: "Tipos de issue de la organización", Perm: authz.OrgIssueTypes, Resp: []orgIssueTypeJSON{},
		Desc: "Con su identificador y cuántos issues tienen cada uno. " + who}
	docs["POST "+issueTypesPath] = opDoc{Tag: tOrgs, Summary: "Crear un tipo de issue", Perm: authz.OrgIssueTypes, Body: orgIssueTypeIn{}, Resp: orgIssueTypeJSON{}, Status: 201,
		Desc: "Hasta 10 por organización; `color` en hexadecimal de seis cifras. " + who}
	docs["PATCH "+issueTypesPath+"/{type}"] = opDoc{Tag: tOrgs, Summary: "Cambiar un tipo de issue", Perm: authz.OrgIssueTypes, Body: orgIssueTypeIn{}, Resp: orgIssueTypeJSON{},
		Desc: "`{type}` es su nombre o su identificador; lo que no se diga queda como está. " + who}
	docs["DELETE "+issueTypesPath+"/{type}"] = opDoc{Tag: tOrgs, Summary: "Borrar un tipo de issue", Perm: authz.OrgIssueTypes, Resp: orgIssueTypeRemovedJSON{},
		Query: []Param{{Name: "confirm", In: "query", Type: "boolean", Desc: "Con `true` borra; sin él solo dice cuántos issues lo tienen."}},
		Desc:  "Sus issues quedan sin tipo. Sin `confirm=true` no borra: dice cuántos issues lo tienen. " + who}
}

func (a *API) registerIssueTypes() {
	a.handle("GET "+issueTypesPath, a.need(a.orgIssueTypeList))
	a.handle("POST "+issueTypesPath, a.need(a.orgIssueTypeCreate))
	a.handle("PATCH "+issueTypesPath+"/{type}", a.need(a.orgIssueTypeUpdate))
	a.handle("DELETE "+issueTypesPath+"/{type}", a.need(a.orgIssueTypeDelete))
}

// orgForIssueTypes es la organización de la ruta para quien puede definir sus tipos. A quien no es de ella, 404.
func (a *API) orgForIssueTypes(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return org, false
	}
	if err == nil {
		if c.actor.Token != nil && !c.actor.Token.ProjectBounded(org.ID) && a.d.Authz.Can(r.Context(), c.actor, authz.OrgIssueTypes, authz.OrgRes(org.ID)) {
			if a.iss.Issues == nil {
				fail(w, http.StatusServiceUnavailable, "unavailable", "Los issues no están disponibles en esta instalación.")
				return org, false
			}
			return org, true
		}
		if role, rerr := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID); rerr == nil && role != authz.RoleNone {
			a.deny(w, r, c, authz.OrgIssueTypes, "org", org.Slug)
			return org, false
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
	return org, false
}

func (a *API) failIssueType(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, issues.ErrType):
		fail(w, http.StatusNotFound, "not_found", "No existe ese tipo de issue.")
	case errors.Is(err, issues.ErrTypeTaken):
		failConflict(w, "conflict", err)
	case errors.Is(err, issues.ErrTypeName), errors.Is(err, issues.ErrTypeReserved), errors.Is(err, issues.ErrTypeColor), errors.Is(err, issues.ErrTypeLimit):
		failCapped(w, http.StatusUnprocessableEntity, "invalid", err)
	default:
		a.failIssue(w, err)
	}
}

func orgIssueTypeView(t issues.Type) orgIssueTypeJSON {
	return orgIssueTypeJSON{ID: t.ID.String(), Name: t.Name, Color: t.Color, Issues: t.Uses}
}

// orgIssueType busca un tipo de la organización por identificador o por nombre.
func (a *API) orgIssueType(w http.ResponseWriter, r *http.Request, org store.Organization) (issues.Type, bool) {
	all, err := a.iss.Issues.Types(r.Context(), org.ID)
	if err != nil {
		a.failIssueType(w, err)
		return issues.Type{}, false
	}
	said := r.PathValue("type")
	for _, t := range all {
		if t.ID.String() == said || strings.EqualFold(t.Name, said) {
			return t, true
		}
	}
	a.failIssueType(w, issues.ErrType)
	return issues.Type{}, false
}

func (a *API) issueTypeAudit(r *http.Request, c caller, org store.Organization, action, id string) {
	a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "issue_type", ResourceID: id, IP: c.ip}.By(c.actor))
}

func (a *API) orgIssueTypeList(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForIssueTypes(w, r, c)
	if !good {
		return
	}
	all, err := a.iss.Issues.Types(r.Context(), org.ID)
	if err != nil {
		a.failIssueType(w, err)
		return
	}
	out := make([]orgIssueTypeJSON, len(all))
	for i, t := range all {
		out[i] = orgIssueTypeView(t)
	}
	ok(w, out)
}

func (a *API) orgIssueTypeCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForIssueTypes(w, r, c)
	if !good {
		return
	}
	var in orgIssueTypeIn
	if !readStrict(w, r, &in) {
		return
	}
	var name, color string
	if in.Name != nil {
		name = *in.Name
	}
	if in.Color != nil {
		color = *in.Color
	}
	t, err := a.iss.Issues.CreateType(r.Context(), org.ID, name, color)
	if err != nil {
		a.failIssueType(w, err)
		return
	}
	a.issueTypeAudit(r, c, org, audit.IssueTypeCreated, t.ID.String())
	view := orgIssueTypeView(t)
	view.URL = a.webURL("/orgs/" + org.Slug + "/tipos-de-issue")
	created(w, view)
}

func (a *API) orgIssueTypeUpdate(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForIssueTypes(w, r, c)
	if !good {
		return
	}
	t, good := a.orgIssueType(w, r, org)
	if !good {
		return
	}
	var in orgIssueTypeIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.Name != nil {
		t.Name = *in.Name
	}
	if in.Color != nil {
		t.Color = *in.Color
	}
	if err := a.iss.Issues.UpdateType(r.Context(), org.ID, t.ID, t.Name, t.Color); err != nil {
		a.failIssueType(w, err)
		return
	}
	a.issueTypeAudit(r, c, org, audit.IssueTypeUpdated, t.ID.String())
	// El servicio limpia el nombre y el color: se devuelve lo guardado.
	all, err := a.iss.Issues.Types(r.Context(), org.ID)
	if err != nil {
		a.failIssueType(w, err)
		return
	}
	for _, x := range all {
		if x.ID == t.ID {
			t = x
		}
	}
	ok(w, orgIssueTypeView(t))
}

func (a *API) orgIssueTypeDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForIssueTypes(w, r, c)
	if !good {
		return
	}
	t, good := a.orgIssueType(w, r, org)
	if !good {
		return
	}
	out := orgIssueTypeRemovedJSON{Name: t.Name, Issues: t.Uses}
	if r.URL.Query().Get("confirm") == "true" {
		if err := a.iss.Issues.DeleteType(r.Context(), org.ID, c.actor, t.ID); err != nil {
			a.failIssueType(w, err)
			return
		}
		a.issueTypeAudit(r, c, org, audit.IssueTypeDeleted, t.ID.String())
		out.Removed = true
	}
	ok(w, out)
}

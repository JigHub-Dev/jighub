package api

// Propiedades de los proyectos de una organización por la API (docs/diseno/propiedades-de-proyecto.md): las definiciones se
// leen, los valores se leen y se ponen, y la lista de proyectos de la organización se filtra con ?property=nombre:valor
// (nombre: sin valor, los que no la tienen).
// Definirlas es de la web. Quien no es de la organización no las ve, ni en proyectos públicos.

import (
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

type propertyJSON struct {
	Name string `json:"name"`
	// Type es text o list.
	Type string `json:"type"`
	// Options son los valores que admite una de lista.
	Options []string `json:"options,omitempty"`
	// Required es que no se puede dejar vacía al editar un proyecto.
	Required bool `json:"required"`
	// Default es el valor con el que nacen los proyectos nuevos, si lo hay.
	Default string `json:"default,omitempty"`
}

type projectPropertiesJSON struct {
	// Properties tiene solo las que tienen valor, por nombre.
	Properties map[string]string `json:"properties"`
	// Missing son los nombres de las obligatorias que el proyecto aún no tiene.
	Missing []string `json:"missing,omitempty"`
}

type projectPropertiesIn struct {
	// Properties son las que cambian, por nombre; las demás quedan como están. "" o null quitan el valor.
	Properties map[string]string `json:"properties"`
}

func (a *API) registerProperties() {
	a.registerPropertyDefinitions()
	a.handle("GET /api/v1/orgs/{org}/properties", a.need(a.orgPropertyList))
	a.handle("GET /api/v1/projects/{org}/{project}/properties", a.need(a.projectPropertiesGet))
	a.handle("PATCH /api/v1/projects/{org}/{project}/properties", a.need(a.projectPropertiesSet))
}

func (a *API) orgPropertyList(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	defs, err := a.d.Q.ListOrgProperties(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las propiedades.")
		return
	}
	out := []propertyJSON{}
	for _, d := range defs {
		out = append(out, propertyJSON{Name: d.Name, Type: d.Kind, Options: d.Options, Required: d.Required, Default: d.DefaultValue})
	}
	key := func(p propertyJSON) string { return strings.ToLower(p.Name) }
	sort.SliceStable(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	if pg, good := paginate(w, r, out, key, ascKey); good {
		ok(w, pg)
	}
}

// propertiesProject es el proyecto de la ruta para quien además es de su organización.
func (a *API) propertiesProject(w http.ResponseWriter, r *http.Request, c caller) (store.Project, bool) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return p, false
	}
	role, err := a.d.Authz.OrgRole(r.Context(), c.actor, p.OrgID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return p, false
	}
	if role == authz.RoleNone {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return p, false
	}
	return p, true
}

func (a *API) writeProjectProperties(w http.ResponseWriter, r *http.Request, p store.Project) {
	defs, err := a.d.Q.ListOrgProperties(r.Context(), p.OrgID)
	var values map[uuid.UUID]map[uuid.UUID]string
	if err == nil {
		values, err = accounts.ProjectPropertyValues(r.Context(), a.d.Q, p.OrgID, []uuid.UUID{p.ID})
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las propiedades.")
		return
	}
	out := projectPropertiesJSON{Properties: map[string]string{}, Missing: accounts.MissingProperties(defs, values[p.ID])}
	for _, d := range defs {
		if v := values[p.ID][d.ID]; v != "" {
			out.Properties[d.Name] = v
		}
	}
	ok(w, out)
}

func (a *API) projectPropertiesGet(w http.ResponseWriter, r *http.Request, c caller) {
	if p, good := a.propertiesProject(w, r, c); good {
		a.writeProjectProperties(w, r, p)
	}
}

func (a *API) projectPropertiesSet(w http.ResponseWriter, r *http.Request, c caller) {
	p, good := a.propertiesProject(w, r, c)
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
	var in projectPropertiesIn
	if !readStrict(w, r, &in) {
		return
	}
	defs, err := a.d.Q.ListOrgProperties(r.Context(), p.OrgID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las propiedades.")
		return
	}
	values := map[uuid.UUID]string{}
	for name, v := range in.Properties {
		d, found := propertyNamed(defs, name)
		if !found {
			fail(w, http.StatusBadRequest, "invalid_request", "No existe la propiedad «"+name+"».")
			return
		}
		if _, twice := values[d.ID]; twice {
			fail(w, http.StatusBadRequest, "invalid_request", "La propiedad «"+d.Name+"» viene dos veces.")
			return
		}
		values[d.ID] = v
	}
	if err := a.d.Accounts.SetProjectProperties(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, values); err != nil {
		a.failAccounts(w, err)
		return
	}
	a.writeProjectProperties(w, r, p)
}

func propertyNamed(defs []store.OrgProperty, name string) (store.OrgProperty, bool) {
	for _, d := range defs {
		if strings.EqualFold(d.Name, strings.TrimSpace(name)) {
			return d, true
		}
	}
	return store.OrgProperty{}, false
}

// filterByProperties aplica los ?property=nombre:valor de la petición a los proyectos de org que quien pide puede leer; con
// el valor vacío pide los que no la tienen. Sin ellos devuelve la lista tal cual. Filtrar es ver los valores: pide ser de la organización, y a quien no lo es se le
// responde como si no existiera.
func (a *API) filterByProperties(w http.ResponseWriter, r *http.Request, c caller, org store.Organization, visible []store.Project) ([]store.Project, bool) {
	raw := r.URL.Query()["property"]
	if len(raw) == 0 {
		return visible, true
	}
	if !a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return nil, false
	}
	if len(raw) > accounts.MaxOrgProperties {
		fail(w, http.StatusBadRequest, "invalid_request", "Demasiados filtros de propiedades.")
		return nil, false
	}
	defs, err := a.d.Q.ListOrgProperties(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las propiedades.")
		return nil, false
	}
	want := map[uuid.UUID]string{}
	for _, f := range raw {
		name, value, found := strings.Cut(f, ":")
		if !found {
			fail(w, http.StatusBadRequest, "invalid_request", "property se escribe nombre:valor, o nombre: para los que no la tienen.")
			return nil, false
		}
		d, found := propertyNamed(defs, name)
		if !found {
			fail(w, http.StatusBadRequest, "invalid_request", "No existe la propiedad «"+name+"».")
			return nil, false
		}
		if _, twice := want[d.ID]; twice {
			fail(w, http.StatusBadRequest, "invalid_request", "La propiedad «"+d.Name+"» viene dos veces.")
			return nil, false
		}
		want[d.ID] = strings.TrimSpace(value)
	}
	var ids []uuid.UUID
	for _, p := range visible {
		if p.OrgID == org.ID {
			ids = append(ids, p.ID)
		}
	}
	values, err := accounts.ProjectPropertyValues(r.Context(), a.d.Q, org.ID, ids)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las propiedades.")
		return nil, false
	}
	out := []store.Project{}
	for _, p := range visible {
		if p.OrgID == org.ID && accounts.MatchProperties(values[p.ID], want) {
			out = append(out, p)
		}
	}
	return out, true
}

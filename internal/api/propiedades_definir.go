package api

import (
	"errors"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Definir las propiedades de una organización y ponerlas en varios proyectos a la vez.

const (
	propertiesRoute     = "/api/v1/orgs/{org}/properties"
	propertyValuesRoute = "/api/v1/orgs/{org}/property-values"
	maxBulkProjects     = 100
)

type propertyValuesIn struct {
	Projects []string `json:"projects"`
	// Properties como en un solo proyecto: "" quita el valor.
	Properties map[string]string `json:"properties"`
}

type propertyValuesJSON struct {
	Project string `json:"project"`
}

func init() {
	const who = "Pide ser dueño. Un token o un agente, además, el permiso `org.properties` marcado."
	docs["POST "+propertiesRoute] = opDoc{Tag: tOrgs, Summary: "Definir una propiedad", Perm: authz.OrgProperties, Body: propertyJSON{}, Status: 201, NoContent: true, Desc: who}
	docs["PUT "+propertiesRoute+"/{name}"] = opDoc{Tag: tOrgs, Summary: "Cambiar una propiedad", Perm: authz.OrgProperties, Body: propertyJSON{}, NoContent: true,
		Desc: "Sustituye la definición; el tipo no cambia. Un valor que se quita de la lista se borra de los proyectos y no se deshace: si hay alguno puesto, lo hace una persona (a un agente, 403 `people_only`). " + who}
	docs["DELETE "+propertiesRoute+"/{name}"] = opDoc{Tag: tOrgs, Summary: "Borrar una propiedad y sus valores", Perm: authz.OrgProperties, NoContent: true, Desc: "La que borra un agente queda en la papelera de la organización (`/orgs/{org}/removed`) con sus valores. " + who}
	docs["PATCH "+propertyValuesRoute] = opDoc{Tag: tOrgs, Summary: "Poner propiedades en varios proyectos", Perm: authz.ProjectSettings, Body: propertyValuesIn{}, Resp: []propertyValuesJSON{},
		Desc: "Hasta 100 proyectos. Cambian todos o ninguno; el error dice cuál lo impide."}
}

func (a *API) registerPropertyDefinitions() {
	a.handle("POST "+propertiesRoute, a.need(a.propertyCreate))
	a.handle("PUT "+propertiesRoute+"/{name}", a.need(a.propertyUpdate))
	a.handle("DELETE "+propertiesRoute+"/{name}", a.need(a.propertyDelete))
	a.handle("PATCH "+propertyValuesRoute, a.need(a.propertyValuesSet))
}

func (a *API) propertyCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	var in propertyJSON
	if !readStrict(w, r, &in) {
		return
	}
	if _, err := a.d.Accounts.CreateProperty(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org,
		accounts.PropertyInput{Name: in.Name, Kind: in.Type, Options: in.Options, Required: in.Required, Default: in.Default}); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

// definedProperty es la propiedad de la ruta.
func (a *API) definedProperty(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.OrgProperty, bool) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return org, store.OrgProperty{}, false
	}
	defs, err := a.d.Q.ListOrgProperties(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las propiedades.")
		return org, store.OrgProperty{}, false
	}
	d, found := propertyNamed(defs, r.PathValue("name"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No existe esa propiedad.")
	}
	return org, d, found
}

func (a *API) propertyUpdate(w http.ResponseWriter, r *http.Request, c caller) {
	org, d, good := a.definedProperty(w, r, c)
	if !good {
		return
	}
	var in propertyJSON
	if !readStrict(w, r, &in) {
		return
	}
	if err := a.d.Accounts.UpdateProperty(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, d.ID,
		accounts.PropertyInput{Name: in.Name, Options: in.Options, Required: in.Required, Default: in.Default}); err != nil {
		if errors.Is(err, accounts.ErrPropertyValuesPeople) || errors.Is(err, accounts.ErrPropertyRequiredPeople) {
			fail(w, http.StatusForbidden, "people_only", err.Error())
			return
		}
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) propertyDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, d, good := a.definedProperty(w, r, c)
	if !good {
		return
	}
	if err := a.d.Accounts.DeleteProperty(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, d.ID); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) propertyValuesSet(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	var in propertyValuesIn
	if !readStrict(w, r, &in) {
		return
	}
	if len(in.Projects) == 0 || len(in.Projects) > maxBulkProjects || len(in.Properties) == 0 {
		fail(w, http.StatusBadRequest, "invalid_request", "Di las propiedades y entre 1 y 100 proyectos.")
		return
	}
	defs, err := a.d.Q.ListOrgProperties(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las propiedades.")
		return
	}
	values := accounts.PropertyValues{}
	for name, v := range in.Properties {
		d, found := propertyNamed(defs, name)
		if !found {
			fail(w, http.StatusBadRequest, "invalid_request", "No existe la propiedad «"+name+"».")
			return
		}
		values[d.ID] = v
	}
	if err := a.d.Accounts.SetPropertiesOnProjects(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, in.Projects, values); err != nil {
		a.failAccounts(w, err)
		return
	}
	out := []propertyValuesJSON{}
	for _, name := range in.Projects {
		out = append(out, propertyValuesJSON{Project: name})
	}
	ok(w, out)
}

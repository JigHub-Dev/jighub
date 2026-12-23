package api

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// La papelera de la organización: los tipos de issue y las propiedades de proyecto que quitó un agente. Cada tipo se ve y se
// restaura con el permiso que pide borrarlo; eliminar para siempre, además, es de personas.

func (a *API) removedOrgRoutes() {
	const p = "/api/v1/orgs/{org}/removed"
	a.handle("GET "+p, a.need(a.orgRemoved))
	a.handle("POST "+p+"/{id}/restore", a.need(a.orgRemovedRestore))
	a.handle("DELETE "+p+"/{id}", a.need(a.orgRemovedPurge))
}

// orgRemovedPerm es el permiso de cada tipo: con token, el marcado; con sesión, ser dueño.
func orgRemovedPerm(c caller, kind papelera.Kind) authz.Action {
	switch {
	case c.actor.Token == nil:
		return authz.OrgSettings
	case kind == papelera.IssueType:
		return authz.OrgIssueTypes
	}
	return authz.OrgProperties
}

func (a *API) mayOrgRemoved(r *http.Request, c caller, org store.Organization, kind papelera.Kind) bool {
	if c.actor.Token != nil && c.actor.Token.ProjectBounded(org.ID) {
		return false
	}
	return a.d.Authz.Can(r.Context(), c.actor, orgRemovedPerm(c, kind), authz.OrgRes(org.ID))
}

func (a *API) orgRemoved(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	list, err := a.iss.Issues.RemovedOrg(r.Context(), org.ID)
	if err != nil {
		a.failProjectRemoved(w, err)
		return
	}
	may := map[papelera.Kind]bool{
		papelera.IssueType:   a.mayOrgRemoved(r, c, org, papelera.IssueType),
		papelera.OrgProperty: a.mayOrgRemoved(r, c, org, papelera.OrgProperty),
	}
	out := removedOut{Data: make([]removedJSON, 0, len(list)), Truncated: len(list) >= papelera.MaxList}
	for _, e := range list {
		if may[e.Kind] {
			out.Data = append(out.Data, toRemoved(e))
		}
	}
	ok(w, out)
}

func (a *API) orgRemovedEntry(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, papelera.Entry, bool) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return org, papelera.Entry{}, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failProjectRemoved(w, papelera.ErrNotFound)
		return org, papelera.Entry{}, false
	}
	e, err := a.iss.Issues.RemovedOrgEntry(r.Context(), org.ID, id)
	if err != nil {
		a.failProjectRemoved(w, err)
		return org, e, false
	}
	if !a.mayOrgRemoved(r, c, org, e.Kind) {
		a.deny(w, r, c, orgRemovedPerm(c, e.Kind), "org", org.Slug)
		return org, e, false
	}
	return org, e, true
}

// orgRemovedAudit anota la vuelta o la eliminación como un cambio de lo que era.
func (a *API) orgRemovedAudit(r *http.Request, c caller, org store.Organization, e papelera.Entry) {
	action := audit.OrgPropertyChanged
	if e.Kind == papelera.IssueType {
		action = audit.IssueTypeUpdated
	}
	a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "org", ResourceID: org.Slug, IP: c.ip,
		Detail: map[string]any{"nombre": e.Name}}.By(c.actor))
}

func (a *API) orgRemovedRestore(w http.ResponseWriter, r *http.Request, c caller) {
	org, e, good := a.orgRemovedEntry(w, r, c)
	if !good {
		return
	}
	if _, err := a.iss.Issues.RestoreRemovedOrg(r.Context(), org.ID, e.ID); err != nil {
		a.failProjectRemoved(w, err)
		return
	}
	a.orgRemovedAudit(r, c, org, e)
	ok(w, toRemoved(e))
}

func (a *API) orgRemovedPurge(w http.ResponseWriter, r *http.Request, c caller) {
	org, e, good := a.orgRemovedEntry(w, r, c)
	if !good {
		return
	}
	if err := a.iss.Issues.PurgeRemovedOrg(r.Context(), org.ID, c.actor, e.ID); err != nil {
		a.failProjectRemoved(w, err)
		return
	}
	a.orgRemovedAudit(r, c, org, e)
	w.WriteHeader(http.StatusNoContent)
}

func init() {
	p := "/api/v1/orgs/{org}/removed"
	docs["GET "+p] = opDoc{Tag: tOrgs, Summary: "Papelera de la organización", Perm: authz.OrgRead, Resp: removedOut{},
		Desc: "Los tipos de issue y las propiedades de proyecto que quitaron los agentes. Solo salen los que puedes borrar (`org.issue_types`, `org.properties`)."}
	docs["POST "+p+"/{id}/restore"] = opDoc{Tag: tOrgs, Summary: "Restaurar algo de la papelera de la organización", Perm: authz.OrgRead, Resp: removedJSON{},
		Desc: "Con el permiso de su tipo. El tipo vuelve a sus issues y la propiedad, con su valor en cada proyecto. 409 si ya hay otro con ese nombre."}
	docs["DELETE "+p+"/{id}"] = opDoc{Tag: tOrgs, Summary: "Eliminar para siempre algo de la papelera de la organización", Perm: authz.OrgRead, NoContent: true,
		Desc: "Solo una persona con el permiso de su tipo: a un agente responde 403 `people_only`."}
}

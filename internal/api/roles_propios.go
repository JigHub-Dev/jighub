package api

// Los roles propios de la organización (docs/diseno/roles-propios.md). Solo lectura: definirlos y ponerlos reparte acceso y es
// de una persona en la web.

import (
	"net/http"
	"sort"

	"jighub/internal/authz"
)

type customRoleJSON struct {
	Name        string   `json:"name"`
	Base        string   `json:"base"`        // reader, contributor o maintainer
	Permissions []string `json:"permissions"` // lo que suma a la base
}

const customRolesRoute = "GET /api/v1/orgs/{org}/roles"

func init() {
	docs[customRolesRoute] = opDoc{Tag: tOrgs, Summary: "Roles propios de una organización", Perm: authz.OrgRead, List: true, Resp: customRoleJSON{}, Query: paged(),
		Desc: "Un rol de serie más permisos sueltos de proyecto. Cuál tiene cada acceso sale en `custom_role` de los accesos del proyecto. Crearlos, cambiarlos y ponerlos es de una persona en la web."}
}

func (a *API) customRoles(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Q.ListCustomRoles(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los roles.")
		return
	}
	out := make([]customRoleJSON, len(rows))
	for i, x := range rows {
		out[i] = customRoleJSON{Name: x.Name, Base: x.BaseRole, Permissions: x.Permissions}
	}
	sort.SliceStable(out, func(i, k int) bool { return out[i].Name < out[k].Name })
	if pg, good := paginate(w, r, out, func(x customRoleJSON) string { return x.Name }, ascKey); good {
		ok(w, pg)
	}
}

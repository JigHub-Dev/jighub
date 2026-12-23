package api

// Los cargos de una organización, solo para leerlos: darlos o quitarlos es dar poder y lo hace un dueño en la web.

import (
	"net/http"

	"jighub/internal/authz"
)

type orgDutyJSON struct {
	Duty        string `json:"duty"` // security | billing
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name"`
}

const orgDutiesRoute = "GET /api/v1/orgs/{org}/duties"

func (a *API) registerOrgDuties() {
	a.handle(orgDutiesRoute, a.need(a.orgDuties))
}

func init() {
	docs[orgDutiesRoute] = opDoc{Tag: tOrgs, Summary: "Cargos de una organización", Perm: authz.OrgRead, Resp: []orgDutyJSON{},
		Desc: "Quién tiene cada cargo (`security`, `billing`). Solo para miembros. Se dan y se quitan en la web, por un dueño."}
}

func (a *API) orgDuties(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	// Una organización pública se lee desde fuera; sus cargos, no.
	if role, err := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID); err != nil || role == authz.RoleNone {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	rows, err := a.d.Q.ListOrgDuties(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los cargos.")
		return
	}
	out := []orgDutyJSON{}
	for _, x := range rows {
		out = append(out, orgDutyJSON{Duty: x.Duty, Handle: x.Handle, DisplayName: x.DisplayName})
	}
	ok(w, out)
}

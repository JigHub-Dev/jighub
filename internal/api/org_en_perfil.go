package api

// Enseñar o no una organización tuya en tu perfil, el botón de la lista de organizaciones. Es lo propio de quien llama.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/store"
)

const orgOnProfilePath = "/api/v1/orgs/{org}/on-profile"

type orgOnProfileBody struct {
	OnProfile *bool `json:"on_profile"`
}

func init() {
	docs["PUT "+orgOnProfilePath] = opDoc{Tag: tOrgs, Summary: "Enseñar una organización tuya en tu perfil", Perm: authz.UserProfile, Body: orgOnProfileBody{}, Resp: orgOnProfileBody{},
		Desc: "Solo de una organización de la que eres miembro."}
}

func (a *API) registerOrgOnProfile() {
	a.handle("PUT "+orgOnProfilePath, a.need(a.orgOnProfilePut))
}

func (a *API) orgOnProfilePut(w http.ResponseWriter, r *http.Request, c caller) {
	_, u, good := a.ownProfile(w, r, c, authz.UserProfile)
	if !good {
		return
	}
	var in orgOnProfileBody
	if !strictJSON(w, r, &in) {
		return
	}
	if in.OnProfile == nil {
		invalidProfile(w, "Falta `on_profile` (true o false).")
		return
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No eres miembro de esa organización.")
		return
	}
	n, err := a.d.Q.SetOrgOnProfile(r.Context(), store.SetOrgOnProfileParams{OrgID: org.ID, UserID: u.ID, OnProfile: *in.OnProfile})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar.")
		return
	}
	if n == 0 {
		fail(w, http.StatusNotFound, "not_found", "No eres miembro de esa organización.")
		return
	}
	ok(w, in)
}

package api

// El cupo de troncos por responsable y el propósito de `principal`, el formulario de la página de troncos.

import (
	"net/http"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/trunks"
)

const trunkSettingsPath = "/api/v1/projects/{org}/{project}/trunk-settings"

type trunkSettingsJSON struct {
	PerOwner         int    `json:"per_owner"` // troncos abiertos por responsable
	PrincipalPurpose string `json:"principal_purpose"`
}

type trunkSettingsIn struct {
	PerOwner         *int    `json:"per_owner,omitempty"`
	PrincipalPurpose *string `json:"principal_purpose,omitempty"`
}

func init() {
	docs["GET "+trunkSettingsPath] = opDoc{Tag: tProys, Summary: "Ajustes de troncos", Perm: authz.ProjectSettings, Resp: trunkSettingsJSON{},
		Desc: "Cuántos troncos abiertos puede tener cada responsable y el propósito de `principal`."}
	docs["PATCH "+trunkSettingsPath] = opDoc{Tag: tProys, Summary: "Cambiar los ajustes de troncos", Perm: authz.ProjectTrunks, Body: trunkSettingsIn{}, Resp: trunkSettingsJSON{},
		Desc: "Lo que no mandes queda igual. Un agente puede bajar `per_owner`, no subirlo: el cupo lo frena a él."}
}

func (a *API) registerTrunkSettings() {
	a.handle("GET "+trunkSettingsPath, a.need(a.trunkSettingsGet))
	a.handle("PATCH "+trunkSettingsPath, a.need(a.trunkSettingsPatch))
}

func (a *API) trunkSettingsGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	st, err := a.rel.Trunks.Settings(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	ok(w, trunkSettingsJSON{PerOwner: st.PerOwner, PrincipalPurpose: st.PrincipalPurpose})
}

func (a *API) trunkSettingsPatch(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	if !a.can(r.Context(), c, authz.ProjectTrunks, p) {
		a.deny(w, r, c, authz.ProjectTrunks, "project", p.ID.String())
		return
	}
	var in trunkSettingsIn
	if !readStrict(w, r, &in) {
		return
	}
	if c, p, good = a.stillMayTrunks(w, r, c, p, authz.ProjectSettings); !good { // recibir el cuerpo puede tardar
		return
	}
	st, err := a.rel.Trunks.Settings(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	if in.PerOwner != nil {
		if !c.actor.IsHuman() && *in.PerOwner > st.PerOwner {
			fail(w, http.StatusForbidden, "forbidden", "Un agente no sube el cupo de troncos: eso lo hace una persona.")
			return
		}
		st.PerOwner = *in.PerOwner
	}
	if in.PrincipalPurpose != nil {
		st.PrincipalPurpose = strings.TrimSpace(*in.PrincipalPurpose)
	}
	if err := a.rel.Trunks.SaveSettings(r.Context(), p.ID, st); err != nil {
		if !trunks.IsUserError(err) {
			fail(w, http.StatusInternalServerError, "server_error", "No se guardaron los ajustes.")
			return
		}
		a.failTrunk(w, err)
		return
	}
	a.au.Log(r.Context(), audit.TrunkSettings(p.OrgID, p.ID, c.ip, st.PerOwner).By(c.actor))
	ok(w, trunkSettingsJSON{PerOwner: st.PerOwner, PrincipalPurpose: st.PrincipalPurpose})
}

package api

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/enclaro"
)

// Cambiar quién ve un proyecto. El trabajo, con su permiso, reglas, cupos y auditoría, es accounts.SetVisibility: el mismo de la
// web. A la persona la web le pide además confirmar su identidad; aquí solo llegan tokens, y eso lo sustituye haber marcado
// `project.visibility` al crear el token o al aprobar `jh` (authz.TokenMarked). Lo de un agente lo decide authz/marcados.go.

type visibilityIn struct {
	Visibility string `json:"visibility"`
	// AllowSecrets confirma las rutas de un 422 `possible_secret`: abrir el proyecto con esas claves en su historia.
	AllowSecrets []string `json:"allow_secrets,omitempty"`
}

const visibilityRoute = "PUT /api/v1/projects/{org}/{project}/visibility"

func init() {
	docs[visibilityRoute] = opDoc{Tag: tProys, Summary: "Cambiar la visibilidad de un proyecto", Perm: authz.ProjectVisibility, Body: visibilityIn{}, Resp: projectJSON{},
		Desc: "`visibility` es `private`, `internal` o `public`. " + enclaro.AlHacerPublico + " Pide `project.visibility`, que la persona marca al crear el token (personal o " +
			"de su agente) o al aprobar `jh`, y que pueda hoy cambiarla en ese proyecto; un agente además tiene que contribuir en él. " +
			"Una aplicación OAuth no lo lleva. Valen las reglas de la web: organización privada, " +
			"reglas de organización y copias nunca más visibles que su original. Queda en la auditoría con quien la cambió. " + revealDesc}
}

func (a *API) projectVisibility(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	var in visibilityIn
	if !readStrict(w, r, &in) {
		return
	}
	out, err := a.d.Accounts.SetVisibility(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, in.Visibility, in.AllowSecrets...)
	if err != nil {
		if a.failReveal(w, err) {
			return
		}
		a.failAccounts(w, err)
		return
	}
	ok(w, a.projectView(r.Context(), c, org, out, true))
}

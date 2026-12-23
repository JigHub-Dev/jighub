package api

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Cambiar quién ve un proyecto. El trabajo, con su permiso, reglas, cupos y auditoría, es accounts.SetVisibility: el mismo de la
// web. A la persona la web le pide además confirmar su identidad; aquí solo llegan tokens, y eso lo sustituye haber marcado
// `project.visibility` al crear el token o al aprobar `jh` (authz.TokenMarked). Lo de un agente lo decide authz/marcados.go.

type visibilityIn struct {
	Visibility string `json:"visibility"`
}

const visibilityRoute = "PUT /api/v1/projects/{org}/{project}/visibility"

func init() {
	docs[visibilityRoute] = opDoc{Tag: tProys, Summary: "Cambiar la visibilidad de un proyecto", Perm: authz.ProjectVisibility, Body: visibilityIn{}, Resp: projectJSON{},
		Desc: "`visibility` es `private`, `internal` o `public`. Pide `project.visibility`, que la persona marca al crear el token (personal o " +
			"de su agente) o al aprobar `jh`, y que pueda hoy cambiarla en ese proyecto; un agente además tiene que contribuir en él. " +
			"Una aplicación OAuth no lo lleva. Valen las reglas de la web: organización privada, " +
			"reglas de organización y copias nunca más visibles que su original. Queda en la auditoría con quien la cambió."}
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
	out, err := a.d.Accounts.SetVisibility(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, in.Visibility)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, a.projectView(r.Context(), c, org, out, true))
}

package api

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Desenlazar un proyecto de su origen (`jig push`). El trabajo, con su permiso y auditoría, es onboarding.Unlink: el mismo de
// la web.

type unlinkIn struct {
	Confirm string `json:"confirm"`
}

const unlinkRoute = "POST /api/v1/projects/{org}/{project}/unlink"

func init() {
	docs[unlinkRoute] = opDoc{Tag: tProys, Summary: "Desenlazar un proyecto de su origen", Perm: authz.ProjectArchive, Body: unlinkIn{}, Resp: projectJSON{},
		Desc: "Un proyecto con `receive_only` deja de recibir las subidas de `jig push` y admite cambios propios, con su historia y sus " +
			"`@N`. No tiene vuelta atrás. `confirm` es el nombre del proyecto. Pide `project.archive`, marcado al crear el token o al " +
			"aprobar `jh`, ser dueño y ser una persona: un agente recibe 403. Con un servidor de jig anterior a la 308, 409."}
}

func (a *API) projectUnlink(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.templatesReady(w) {
		return
	}
	var in unlinkIn
	if !readStrict(w, r, &in) {
		return
	}
	if err := a.onb.Unlink(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, in.Confirm); err != nil {
		a.failTemplate(w, err)
		return
	}
	ok(w, a.projectView(r.Context(), c, org, p, true))
}

package api

import (
	"net/http"
	"strconv"

	"jighub/internal/proposals"
)

type propRunIn struct {
	Version int `json:"version"`
}

// propApproveRun es «Aprobar correr las pruebas» de la web: deja que el código de una propuesta de fuera se pruebe en las máquinas
// del proyecto. Es de una persona, como ahí (a los formularios solo llega una sesión): un agente no puede aflojar esa protección.
// Vale para la versión que se miró, y quién puede lo decide además el servicio (proposals.RunnerVeto).
func (a *API) propApproveRun(w http.ResponseWriter, r *http.Request, c caller) {
	if !c.actor.IsHuman() { // antes de mirar nada: la respuesta es la misma exista o no la propuesta
		fail(w, http.StatusForbidden, "forbidden", "Dejar que las máquinas del proyecto ejecuten código de fuera lo decide una persona: pídeselo a quien lo mantiene.")
		return
	}
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "proposal", strconv.Itoa(pr.Number)) || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in propRunIn
	if !decodeBody(w, r, &in) {
		return
	}
	if in.Version <= 0 {
		fail(w, http.StatusUnprocessableEntity, "version_required", "Falta `version`: la versión de la propuesta que miraste.")
		return
	}
	if pr.State != proposals.StateOpen {
		fail(w, http.StatusConflict, "conflict", "La propuesta ya no está abierta.")
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	if err := a.prop.Props.ApproveChecks(r.Context(), p, u, pr.Number, in.Version); err != nil {
		a.failProp(w, err)
		return
	}
	got, err := a.prop.Props.Get(r.Context(), p, pr.Number)
	if err != nil {
		a.failProp(w, err)
		return
	}
	ok(w, a.propView(a.projectBase(org.Slug, p.Slug), got))
}

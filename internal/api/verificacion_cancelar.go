package api

// Cancelar la corrida del verificador que está en marcha, como el botón de Verificación en la web. Pide project.settings (quien
// mantiene el proyecto). Cancelada no es fallida: jig no anota resultado, no culpa ni revierte y @verde no se mueve.

import (
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
)

type verifyCancelJSON struct {
	// Cancelled es false si no había nada en marcha.
	Cancelled bool   `json:"cancelled"`
	Phase     string `json:"phase,omitempty"`
	Tip       uint64 `json:"tip,omitempty"`
}

func (a *API) registerVerifyCancel() {
	a.handle("POST /api/v1/projects/{org}/{project}/verification/cancel", a.need(a.verifyCancel))
}

func init() {
	docs["POST "+projectGroup+"/verification/cancel"] = opDoc{Tag: tVivo, Summary: "Cancelar la corrida en marcha", Perm: authz.ProjectSettings, Resp: verifyCancelJSON{},
		Desc: "Detiene la corrida que el verificador tenga en marcha: no anota resultado, no culpa ni revierte y `@verde` no se mueve. Sin nada en marcha, `cancelled: false`. Queda en la auditoría."}
}

func (a *API) verifyCancel(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	if !a.gateBlocked(w, r, c, p) {
		return
	}
	ctx, cancel := jigd.Uncut(r.Context()) // jig puede detener la corrida aunque se corte la petición, y tiene que constar
	defer cancel()
	res, err := a.t.JD.VerifyCancel(ctx, p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	if res.Cancelled {
		a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.VerifyCancelled, ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
			Detail: map[string]any{"punta": res.Tip, "fase": res.Phase, "origen": "api"}}.By(c.actor))
	}
	if a.t.OnVerifyCancel != nil {
		a.t.OnVerifyCancel(p)
	}
	ok(w, verifyCancelJSON{Cancelled: res.Cancelled, Phase: res.Phase, Tip: res.Tip})
}

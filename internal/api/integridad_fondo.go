package api

// La comprobación de integridad en segundo plano (internal/integridad/fondo.go): POST /api/v1/instance/integrity la arranca y
// GET …/integrity/last da la última que terminó.

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/integridad"
	"jighub/internal/store"
)

type integrityStartJSON struct {
	Started bool `json:"started"`
	Running bool `json:"running"`
}

type integrityLastJSON struct {
	Running    bool           `json:"running"`
	FinishedAt *time.Time     `json:"finished_at"`
	Report     *integrityJSON `json:"report"`
}

func (a *API) instanceIntegrityStart(w http.ResponseWriter, r *http.Request, c caller) {
	// Guarda su resultado: un token solo de lectura no basta.
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "integrity")
		return
	}
	if a.integrity == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no comprueba su integridad por la API.")
		return
	}
	quien := c.actor.ID
	started := a.integrityJob.Lanzar(r.Context(), a.integrity, func(ctx context.Context, informe string) error {
		return a.d.Q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: integridad.ClaveUltimo, Value: informe, UpdatedBy: &quien})
	})
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(integrityStartJSON{Started: started, Running: true})
}

func (a *API) instanceIntegrityLast(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "integrity")
		return
	}
	g, err := integridad.Ultimo(r.Context(), a.d.Q)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer la última comprobación.")
		return
	}
	out := integrityLastJSON{Running: a.integrityJob.Corriendo()}
	if g != nil {
		informe := integrityReport(g.Report)
		out.FinishedAt, out.Report = &g.FinishedAt, &informe
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}

func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["POST /api/v1/instance/integrity"] = opDoc{Tag: tCuenta, Summary: "Comprobar la integridad en segundo plano", Perm: authz.InstanceManage, Resp: integrityStartJSON{},
		Desc: "Para instalaciones grandes: contesta 202 al momento y la comprobación sigue hasta dos horas; el resultado sale en `GET /api/v1/instance/integrity/last`. `started` es false si ese servidor ya tenía una en marcha." + who}
	docs["GET /api/v1/instance/integrity/last"] = opDoc{Tag: tCuenta, Summary: "Última comprobación de integridad en segundo plano", Perm: authz.InstanceManage, Resp: integrityLastJSON{},
		Desc: "`report` es null si nunca terminó ninguna; `running` dice si el servidor que contesta tiene una en marcha." + who}
}

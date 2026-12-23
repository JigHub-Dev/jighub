package api

// Qué falta por configurar en la instalación: GET /api/v1/instance/setup, la lista de /admin/primeros-pasos. De las
// variables de entorno sale el nombre, nunca el valor. Solo para quien administra la instalación.

import (
	"context"
	"net/http"

	"jighub/internal/authz"
)

const instanceSetupPath = "/api/v1/instance/setup"

// SetupStep es una cosa que configurar.
type SetupStep struct {
	Key       string   `json:"key"`
	Title     string   `json:"title"`
	Done      bool     `json:"done"`
	Body      string   `json:"body"`  // qué pasa si falta
	Check     string   `json:"check"` // qué dato lo marca como hecho
	Variables []string `json:"variables"`
	Path      string   `json:"path,omitempty"` // la página donde se arregla, si la hay
}

type instanceSetupJSON struct {
	Done  int         `json:"done"`
	Steps []SetupStep `json:"steps"`
}

// SetSetupSteps conecta la lista que arma la web; sin ella la ruta contesta 503.
func (a *API) SetSetupSteps(f func(context.Context, authz.Actor) ([]SetupStep, error)) {
	a.setupSteps = f
}

func (a *API) registerInstanceSetup() {
	a.handle("GET "+instanceSetupPath, a.need(a.instanceSetupGet))
}

func (a *API) instanceSetupGet(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "setup")
		return
	}
	if a.setupSteps == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no da sus primeros pasos por la API.")
		return
	}
	steps, err := a.setupSteps(r.Context(), c.actor)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := instanceSetupJSON{Steps: []SetupStep{}}
	for _, st := range steps {
		if st.Done {
			out.Done++
		}
		out.Steps = append(out.Steps, st)
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}

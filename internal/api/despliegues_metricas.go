package api

// Métricas de despliegue de un entorno: cuántos, cuánto tarda un cambio en llegar y cuántos salen mal.

import (
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
)

type deploymentStatsJSON struct {
	Environment string  `json:"environment"`
	Days        int     `json:"days"`
	Deployments int     `json:"deployments"`
	PerWeek     float64 `json:"per_week"`
	Failed      int     `json:"failed"`
	Rollbacks   int     `json:"rollbacks"`
	FailureRate float64 `json:"failure_rate"` // fallidos y vueltas atrás sobre los intentos, de 0 a 1
	Changes     int     `json:"changes"`
	// LeadTimeSeconds es la mediana desde que el cambio entró en el tronco hasta llegar al entorno; 0 sin datos.
	LeadTimeSeconds int64 `json:"lead_time_seconds"`
}

func (a *API) registerDeploymentStats() {
	a.handle("GET /api/v1/projects/{org}/{project}/environments/{name}/metrics", a.need(a.envStats))
}

func (a *API) envStats(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	days := 0
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 365 {
			failDetails(w, http.StatusBadRequest, "invalid_request", "«days» va de 1 a 365.", campoerr.Dato{Field: "days", Min: 1, Max: 365})
			return
		}
		days = n
	}
	env, err := a.dep.Deployments.Environment(r.Context(), p, r.PathValue("name"))
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	s, err := a.dep.Deployments.Stats(r.Context(), p, env, days)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	ok(w, deploymentStatsJSON{Environment: env.Name, Days: s.Days, Deployments: s.Deploys, PerWeek: s.PerWeek(), Failed: s.Failed,
		Rollbacks: s.Rollbacks, FailureRate: s.FailureRate(), Changes: s.Changes, LeadTimeSeconds: int64(s.LeadTime.Seconds())})
}

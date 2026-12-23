package api

import (
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/deps"
	"jighub/internal/rls"
)

// GET /api/v1/orgs/{org}/dependency-alerts: los avisos de fallos abiertos de todos los proyectos de la organización en los que
// quien llama puede entrar cambios (project.land, con el alcance del token). De los demás no se lee ni se cuenta nada.

type orgDepAlertJSON struct {
	Project     string    `json:"project"` // organización/proyecto
	ID          string    `json:"id"`
	Severity    string    `json:"severity"` // critical | high | medium | low, o vacío sin clasificar
	Ecosystem   string    `json:"ecosystem"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	VulnID      string    `json:"vuln_id"`
	Summary     string    `json:"summary"`
	FixedIn     string    `json:"fixed_in"` // la menor que arregla este fallo; vacío: sin arreglo publicado
	URL         string    `json:"url"`
	SinceTx     uint64    `json:"since_tx"`
	FirstSeenAt time.Time `json:"first_seen_at"`
}

func (a *API) orgDepsAlerts(w http.ResponseWriter, r *http.Request, c caller) {
	org, refs, good := a.orgOpenProjects(w, r, c)
	if !good {
		return
	}
	if a.t.Deps == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las dependencias no están disponibles en este servidor.")
		return
	}
	severity := r.URL.Query().Get("severity")
	if severity != "" && !slices.Contains(depSeverities, severity) {
		failDetails(w, http.StatusBadRequest, "invalid_request", "`severity` es critical, high, medium, low o unknown.",
			campoerr.Dato{Field: "severity", Allowed: depSeverities})
		return
	}
	names := map[uuid.UUID]string{}
	var ids []uuid.UUID
	for _, ref := range refs {
		if len(ids) < deps.MaxOrgProjects && a.can(r.Context(), c, authz.ProjectLand, ref.Project) {
			ids = append(ids, ref.Project.ID)
			names[ref.Project.ID] = org.Slug + "/" + ref.Project.Slug
		}
	}
	if len(ids) == 0 {
		fail(w, http.StatusForbidden, "forbidden", "Los avisos de fallos los ve quien puede entrar cambios, y aquí no puedes en ningún proyecto de la organización.")
		return
	}
	list, err := a.t.Deps.OrgAlerts(rls.WithOrg(r.Context(), org.ID), ids, severity, deps.MaxOrgAlerts)
	if err != nil {
		failDeps(w, err)
		return
	}
	out := make([]orgDepAlertJSON, 0, len(list))
	for _, x := range list {
		out = append(out, orgDepAlertJSON{Project: names[x.Project], ID: x.ID.String(), Severity: x.Severity, Ecosystem: x.Ecosystem, Name: x.Name,
			Version: x.Version, VulnID: x.VulnID, Summary: x.Summary, FixedIn: x.FixedIn, URL: x.URL, SinceTx: x.SinceTx, FirstSeenAt: x.FirstSeen})
	}
	if pg, good := paginate(w, r, out, func(x orgDepAlertJSON) string { return x.ID }, seqKey); good {
		ok(w, pg)
	}
}

package api

// GET /api/v1/orgs/{org}/environments: qué hay en cada entorno de los proyectos de la organización que se pueden ver.

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

type orgEnvironmentJSON struct {
	Project          string     `json:"project"` // organización/proyecto
	Environment      string     `json:"environment"`
	URL              string     `json:"url,omitempty"`
	Tx               uint64     `json:"tx"` // 0 si no hay nada puesto
	DeployedBy       string     `json:"deployed_by,omitempty"`
	DeployedAt       *time.Time `json:"deployed_at,omitempty"`
	AwaitingApproval int        `json:"awaiting_approval"`
	RunningTx        uint64     `json:"running_tx,omitempty"`
	TrunkTip         uint64     `json:"trunk_tip,omitempty"` // punta del tronco principal: cuánto va atrasado lo puesto
	Locked           bool       `json:"locked"`
	LockReason       string     `json:"lock_reason,omitempty"`
}

func (a *API) orgEnvironments(w http.ResponseWriter, r *http.Request, c caller) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	visible, err := a.d.Authz.VisibleProjects(r.Context(), c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	var mine []store.Project
	for _, p := range visible {
		if p.OrgID == org.ID {
			mine = append(mine, p)
		}
	}
	list, _, err := a.dep.Deployments.Across(r.Context(), c.actor, mine)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los entornos.")
		return
	}
	// Sin nada que enseñar y sin ser de la organización es no encontrarla.
	if len(list) == 0 && !a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	// La punta es un dato de más: sin ella la lista sale igual.
	var tips map[uuid.UUID]uint64
	if a.com.Com != nil && len(list) > 0 {
		ids := make([]uuid.UUID, 0, len(list))
		for _, e := range list {
			ids = append(ids, e.Project.ID)
		}
		if tips, err = a.com.Com.TrunkTips(r.Context(), ids); err != nil {
			slog.WarnContext(r.Context(), "api: puntas de los troncos", "organizacion", org.ID, "error", err)
		}
	}
	out := make([]orgEnvironmentJSON, 0, len(list))
	for _, e := range list {
		j := orgEnvironmentJSON{Project: org.Slug + "/" + e.Project.Slug, Environment: e.Name, URL: e.URL, Tx: e.Tx, DeployedBy: e.By,
			AwaitingApproval: e.Waiting, RunningTx: e.Running, TrunkTip: tips[e.Project.ID], Locked: e.Locked, LockReason: e.LockReason}
		if !e.At.IsZero() {
			at := e.At.UTC()
			j.DeployedAt = &at
		}
		out = append(out, j)
	}
	key := func(j orgEnvironmentJSON) string { return j.Project + " " + j.Environment }
	if pg, good := paginate(w, r, out, key, seqKey); good {
		ok(w, pg)
	}
}

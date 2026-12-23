package api

// El historial de decisiones sobre despliegues: GET …/deployments/approvals, en JSON por páginas o entero en CSV.

import (
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deployments"
)

type deploymentDecisionJSON struct {
	ID          int64     `json:"id"`
	Deployment  string    `json:"deployment"`
	Environment string    `json:"environment"`
	Tx          uint64    `json:"tx"`
	Decision    string    `json:"decision"` // approve | reject | skip | expire | supersede
	By          string    `json:"by"`
	Token       string    `json:"token,omitempty"`
	Note        string    `json:"note,omitempty"`
	At          time.Time `json:"at"`
	RequestedBy string    `json:"requested_by"`
	Agent       bool      `json:"agent"`
	RequestedAt time.Time `json:"requested_at"`
}

func (a *API) depDecisions(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	asCSV, good := csvWanted(w, r)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var env *uuid.UUID
	if name := r.URL.Query().Get("environment"); name != "" {
		e, err := a.dep.Deployments.Environment(r.Context(), p, name)
		if err != nil {
			a.failDep(w, r, c, p, authz.ProjectRead, err)
			return
		}
		env = &e.ID
	}
	var before int64
	if cursor != "" {
		n, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || n <= 0 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		before = n
	}
	limit = min(limit, deployments.PageSize)
	if asCSV {
		limit = deployments.MaxExport
	}
	list, next, err := a.dep.Deployments.Decisions(r.Context(), p, env, before, limit)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	if asCSV {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="aprobaciones-de-despliegue.csv"`)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Truncated", strconv.FormatBool(next != 0))
		_ = deployments.WriteDecisionsCSV(w, list)
		return
	}
	pg := Page[deploymentDecisionJSON]{Data: []deploymentDecisionJSON{}}
	for _, d := range list {
		pg.Data = append(pg.Data, deploymentDecisionJSON{ID: d.ID, Deployment: d.Deployment.String(), Environment: d.Environment, Tx: d.Tx, Decision: d.Kind,
			By: d.By, Token: d.Token, Note: d.Note, At: d.At, RequestedBy: d.RequestedBy, Agent: d.Agent, RequestedAt: d.RequestedAt})
	}
	if next != 0 {
		cur := encodeCursor(strconv.FormatInt(next, 10))
		pg.NextCursor = &cur
		setNextLink(w, r, cur)
	}
	ok(w, pg)
}

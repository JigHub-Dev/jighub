package api

// GET /api/v1/user/review-queue: la cola de «qué me toca revisar, por orden» de quien lleva el token (internal/porrevisar), la
// misma que `/por-revisar` en la web. Un agente tiene la suya (lo que le piden a él); las aprobaciones solo salen a personas.

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
)

type reviewQueueItemJSON struct {
	Kind        string     `json:"kind"`
	Rank        int        `json:"rank"`
	Org         string     `json:"org"`
	Project     string     `json:"project"`
	Number      int        `json:"number,omitempty"`
	Change      uint64     `json:"change,omitempty"`
	Approval    string     `json:"approval,omitempty"`
	Deployment  string     `json:"deployment,omitempty"`
	Environment string     `json:"environment,omitempty"`
	Trunk       string     `json:"trunk,omitempty"`
	Title       string     `json:"title,omitempty"`
	Author      string     `json:"author,omitempty"`
	RequestedBy string     `json:"requested_by,omitempty"`
	Note        string     `json:"note,omitempty"`
	Since       *time.Time `json:"since,omitempty"`
	Version     int        `json:"version,omitempty"`
	SeenVersion int        `json:"seen_version,omitempty"`
	Draft       bool       `json:"draft,omitempty"`
	URL         string     `json:"url"`
	// Resultados de análisis de lo que se pide revisar (en un cambio, los nuevos) y cuántos graves; solo a quien puede verlos.
	Findings        int `json:"findings,omitempty"`
	SevereFindings  int `json:"severe_findings,omitempty"`
	UnmetThresholds int `json:"unmet_thresholds,omitempty"` // umbrales de análisis que la versión no cumple
	FailedTests     int `json:"failed_tests,omitempty"`     // pruebas que fallan, según los resultados enviados
}

type reviewQueueJSON struct {
	Items     []reviewQueueItemJSON `json:"items"`
	Counts    map[string]int        `json:"counts"`
	Truncated bool                  `json:"truncated"`
	// Incomplete: jig no contestó por lo retenido en algún proyecto.
	Incomplete bool `json:"incomplete"`
}

// reviewDecline es DELETE …/review-queue?proposal=N (o change=N): quien lleva el token se quita de una revisión que le pidieron y
// no le toca.
func (a *API) reviewDecline(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.can(ctx, c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	number, _ := strconv.Atoi(r.URL.Query().Get("proposal"))
	change, _ := strconv.ParseUint(r.URL.Query().Get("change"), 10, 63)
	if (number > 0) == (change > 0) || number < 0 || a.t.Reviews == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "Manda `proposal` o `change`, uno de los dos.")
		return
	}
	removed, err := porrevisar.Decline(ctx, a.d.Q, a.prop.Props, a.t.Reviews, p, cp, c.actor, c.convActor(), number, change)
	switch {
	case err != nil:
		a.failProp(w, err)
	case !removed:
		fail(w, http.StatusNotFound, "not_found", "No tenías una revisión pedida ahí.")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *API) reviewQueue(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	scope := r.URL.Query().Get("scope")
	if scope != "" && scope != "all" {
		failChoice(w, http.StatusUnprocessableEntity, "invalid_query", "scope", []string{"all"})
		return
	}
	kinds := porrevisar.Kinds
	if scope == "all" {
		kinds = porrevisar.WaitingKinds
	}
	only := r.URL.Query().Get("only")
	if only != "" && !slices.Contains(kinds, only) {
		failChoice(w, http.StatusUnprocessableEntity, "invalid_query", "only", kinds)
		return
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	orgs := map[uuid.UUID]store.Organization{}
	byID := map[uuid.UUID]store.Project{}
	shown := make([]store.Project, 0, len(visible))
	for _, p := range visible {
		if _, found := orgs[p.OrgID]; !found {
			org, err := a.d.Q.GetOrg(ctx, p.OrgID)
			if err != nil {
				continue
			}
			orgs[p.OrgID] = org
		}
		byID[p.ID] = p
		shown = append(shown, p)
	}
	svc := porrevisar.Service{Q: a.d.Q, Props: a.prop.Props, Authz: a.d.Authz, JD: a.t.JD, Tasks: a.t.TaskRuns, Limits: a.agentLimits, Community: a.com.Com}
	read := svc.Queue
	if scope == "all" {
		read = svc.Waiting
	}
	q, err := read(ctx, c.actor, shown)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo armar la cola de revisión.")
		return
	}
	q = q.Only(only)
	out := reviewQueueJSON{Items: make([]reviewQueueItemJSON, 0, len(q.Items)), Counts: q.Counts, Truncated: q.Truncated, Incomplete: q.Incomplete}
	for _, it := range q.Items {
		p := byID[it.Project]
		org := orgs[p.OrgID]
		j := reviewQueueItemJSON{Kind: it.Kind, Rank: porrevisar.Rank(it.Kind), Org: org.Slug, Project: p.Slug, Number: it.Number, Change: it.Tx,
			Approval: it.Approval, Trunk: it.Trunk, Title: it.Title, Author: it.Author, RequestedBy: it.AskedBy, Note: it.Note,
			Version: it.Rev, SeenVersion: it.SeenRev, Draft: it.Draft, URL: a.projectBase(org.Slug, p.Slug),
			Findings: it.Findings, SevereFindings: it.Severe, UnmetThresholds: it.Unmet,
			FailedTests: it.TestsFailed}
		if !it.Since.IsZero() {
			since := it.Since.UTC()
			j.Since = &since
		}
		switch {
		case it.Path != "" && it.Project == uuid.Nil: // de la cuenta, no de un proyecto
			j.URL = strings.TrimRight(a.d.BaseURL, "/") + it.Path
		case it.Path != "":
			j.URL += it.Path
		case it.Deployment != "":
			j.Deployment, j.Environment = it.Deployment, it.Environment
			j.URL += "/entornos/" + it.Environment
		case it.Approval != "":
			j.URL += "/aprobaciones"
		case it.Tx != 0:
			j.URL += "/cambio/" + strconv.FormatUint(it.Tx, 10)
		default:
			j.URL += "/propuestas/" + strconv.Itoa(it.Number)
		}
		out.Items = append(out.Items, j)
	}
	ok(w, out)
}

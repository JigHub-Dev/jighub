package api

// Estimaciones de issues: la escala del proyecto (internal/issues/estimaciones.go). La estimación de cada issue va en `estimate`
// al abrirlo y en su PATCH.

import (
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issues"
)

type estimateSizeJSON struct {
	Name   string `json:"name"`
	Points int    `json:"points"`
}

type estimateScaleJSON struct {
	// Scale es points, sizes o vacía (el proyecto no estima).
	Scale string             `json:"scale"`
	Sizes []estimateSizeJSON `json:"sizes"`
}

type estimateScaleIn struct {
	Scale *string `json:"scale"`
}

func estimateScaleView(scale string) estimateScaleJSON {
	out := estimateScaleJSON{Scale: scale, Sizes: []estimateSizeJSON{}}
	if scale == issues.EstimateSizes {
		for _, t := range issues.EstimateSizeValues {
			out.Sizes = append(out.Sizes, estimateSizeJSON{Name: t.Name, Points: t.Points})
		}
	}
	return out
}

func (a *API) estimateScaleGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	scale, err := a.iss.Issues.EstimateScale(r.Context(), cp.ID)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	ok(w, estimateScaleView(scale))
}

func (a *API) estimateScalePut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	var in estimateScaleIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Scale == nil {
		a.failIssue(w, issues.ErrEstimateScale)
		return
	}
	if err := a.iss.Issues.SetEstimateScale(r.Context(), cp, *in.Scale); err != nil {
		a.failIssue(w, err)
		return
	}
	a.au.Log(r.Context(), audit.Event{OrgID: &p.OrgID, Action: "project.updated", ResourceKind: "project", ResourceID: p.Slug, IP: c.ip,
		Detail: map[string]any{"estimaciones": *in.Scale}}.By(c.actor))
	ok(w, estimateScaleView(*in.Scale))
}

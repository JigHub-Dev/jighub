package api

// Descartar varios resultados a la vez (internal/analysis/motivos.go): POST …/analysis/findings/dismiss.

import (
	"net/http"

	"jighub/internal/analysis"
	"jighub/internal/authz"

	"github.com/google/uuid"
)

type analysisDismissManyIn struct {
	IDs    []string `json:"ids"` // de 1 a 100
	Reason string   `json:"reason"`
	Cause  string   `json:"cause,omitempty"` // sin ella, other
}

type analysisDismissManyOut struct {
	Dismissed int `json:"dismissed"` // los que ya estaban descartados no cuentan
}

func (a *API) analysisDismissMany(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	var in analysisDismissManyIn
	if !readStrict(w, r, &in) {
		return
	}
	ids := make([]uuid.UUID, len(in.IDs))
	for i, v := range in.IDs {
		id, err := uuid.Parse(v)
		if err != nil {
			failAnalysis(w, analysis.ErrNotFound)
			return
		}
		ids[i] = id
	}
	n, err := a.t.Analysis.DismissMany(r.Context(), p, ids, c.actor, in.Cause, in.Reason, c.ip)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	ok(w, analysisDismissManyOut{Dismissed: n})
}

func init() {
	docs["POST "+projectGroup+"/analysis/findings/dismiss"] = opDoc{Tag: tAnalysis, Summary: "Descartar varios resultados", Perm: authz.ProjectSettings,
		Body: analysisDismissManyIn{}, Resp: analysisDismissManyOut{},
		Desc: "Hasta 100 `ids` con el mismo motivo y categoría. Se descartan todos o ninguno: uno que no existe (404) o que un agente no puede descartar (403) no cambia nada. `dismissed` cuenta los nuevos."}
}

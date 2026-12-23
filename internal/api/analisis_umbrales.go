package api

// Umbrales de análisis de las propuestas (internal/analysis/umbrales.go). Leerlos pide poder entrar cambios; ponerlos y
// quitarlos, mantener el proyecto. Uno que bloquea lo pone, cambia o quita una persona.
//
//	GET    …/analysis/thresholds                lo que el proyecto pide
//	PUT    …/analysis/thresholds                pone o cambia el de esa clase y herramienta
//	DELETE …/analysis/thresholds?kind=&tool=    lo quita

import (
	"errors"
	"net/http"
	"slices"

	"jighub/internal/analysis"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
)

type analysisThresholdJSON struct {
	Kind   string `json:"kind"`             // findings | coverage
	Tool   string `json:"tool,omitempty"`   // la herramienta o el formato de cobertura; vacío, cualquiera
	Level  string `json:"level,omitempty"`  // con findings: error | warning | note
	Min    int    `json:"min,omitempty"`    // con coverage: porcentaje de las líneas cambiadas
	Blocks bool   `json:"blocks,omitempty"` // sin cumplirlo no se une la propuesta
	Trunk  bool   `json:"trunk,omitempty"`  // se mira además en cada @N del principal
}

type analysisThresholdsOut struct {
	Thresholds []analysisThresholdJSON `json:"thresholds"`
}

func (a *API) registerAnalysisThresholds() {
	b := projectGroup + "/analysis/thresholds"
	a.handle("GET "+b, a.need(a.analysisThresholds))
	a.handle("PUT "+b, a.need(a.analysisThresholdPut))
	a.handle("DELETE "+b, a.need(a.analysisThresholdDelete))
}

func (a *API) analysisThresholds(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	list, err := a.t.Analysis.Thresholds(r.Context(), p.ID)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	out := analysisThresholdsOut{Thresholds: []analysisThresholdJSON{}}
	for _, t := range list {
		out.Thresholds = append(out.Thresholds, analysisThresholdJSON(t))
	}
	ok(w, out)
}

func (a *API) analysisThresholdPut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	var in analysisThresholdJSON
	if !readStrict(w, r, &in) {
		return
	}
	saved, err := a.t.Analysis.SaveThreshold(r.Context(), p, analysis.Threshold(in), c.actor, c.ip)
	if err != nil {
		if errors.Is(err, analysis.ErrThreshold) {
			err = campoerr.Con(err, thresholdField(analysis.Threshold(in)))
		}
		failThreshold(w, err)
		return
	}
	ok(w, analysisThresholdJSON(saved))
}

func (a *API) analysisThresholdDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	q := r.URL.Query()
	if err := a.t.Analysis.RemoveThreshold(r.Context(), p, q.Get("kind"), q.Get("tool"), c.actor, c.ip); err != nil {
		failThreshold(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// thresholdField dice qué parte de un umbral no vale.
func thresholdField(t analysis.Threshold) campoerr.Dato {
	levels := []string{"error", "warning", "note"}
	switch t.Kind {
	case analysis.ThresholdFindings:
		if t.Level != "" && !slices.Contains(levels, t.Level) {
			return campoerr.Dato{Field: "level", Allowed: levels}
		}
		return campoerr.Dato{Field: "min", Expected: "nada: con findings no va"}
	case analysis.ThresholdCoverage:
		if t.Level != "" {
			return campoerr.Dato{Field: "level", Expected: "nada: con coverage no va"}
		}
		return campoerr.Dato{Field: "min", Min: 1, Max: 100}
	}
	return campoerr.Dato{Field: "kind", Allowed: []string{analysis.ThresholdFindings, analysis.ThresholdCoverage}}
}

func failThreshold(w http.ResponseWriter, err error) {
	if errors.Is(err, analysis.ErrThreshold) || errors.Is(err, analysis.ErrThresholdLimit) {
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
		return
	}
	failAnalysis(w, err)
}

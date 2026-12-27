package mcpsrv

// Umbrales de análisis de las propuestas, sobre …/analysis/thresholds de la API. Se leen con `analysis_results` (thresholds) y
// cómo queda cada uno en una propuesta sale en lo que le falta para unirse (`get_review` con missing).

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

type analysisThreshold struct {
	Kind   string `json:"kind"`
	Tool   string `json:"tool,omitempty"`
	Level  string `json:"level,omitempty"`
	Min    int    `json:"min,omitempty"`
	Blocks bool   `json:"blocks,omitempty"`
	Trunk  bool   `json:"trunk,omitempty"`
}

func (s *session) analysisThresholds(ctx context.Context, base string, in analysisInput) (string, error) {
	var out struct {
		Thresholds []analysisThreshold `json:"thresholds"`
	}
	if err := s.get(ctx, base+"/analysis/thresholds", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Thresholds) == 0 {
		t.line("El proyecto no pide ningún umbral a las propuestas.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range out.Thresholds {
		what := "resultados nuevos de nivel " + t.inline(x.Level, 20) + " o peor: ninguno"
		if x.Kind == "coverage" {
			what = "cobertura de las líneas cambiadas: al menos " + strconv.Itoa(x.Min) + " %"
		}
		tool := orDash(t.inline(x.Tool, 80))
		blocks := "solo avisa"
		if x.Blocks {
			blocks = "bloquea la unión"
		}
		if x.Trunk {
			blocks += " · también en cada @N del principal"
		}
		t.line("- %s · herramienta %s · %s · %s", t.inline(x.Kind, 20), tool, what, blocks)
	}
	t.close()
	return t.finish(), nil
}

type analysisThresholdInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Kind    string `json:"kind" jsonschema:"findings (sin resultados nuevos) o coverage (cobertura de las líneas cambiadas)"`
	Tool    string `json:"tool,omitempty" jsonschema:"solo esa herramienta o formato de cobertura; sin él, cualquiera"`
	Level   string `json:"level,omitempty" jsonschema:"con findings: error (por defecto), warning o note"`
	Min     int    `json:"min,omitempty" jsonschema:"con coverage: porcentaje mínimo, de 1 a 100"`
	Trunk   bool   `json:"trunk,omitempty" jsonschema:"true: mirarlo además en cada @N del principal (checks jighub/analisis o jighub/cobertura; ahí la cobertura es la total)"`
	Remove  bool   `json:"remove,omitempty" jsonschema:"true: quita ese umbral (solo personas)"`
}

func (s *session) setAnalysisThreshold(ctx context.Context, in analysisThresholdInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Kind != "findings" && in.Kind != "coverage" {
		return "", errors.New("«kind» es findings o coverage")
	}
	path := base + "/analysis/thresholds"
	if in.Remove {
		q := url.Values{"kind": {in.Kind}, "tool": {in.Tool}}
		if err := s.call(ctx, http.MethodDelete, path+"?"+q.Encode(), nil, nil); err != nil {
			return "", err
		}
		return s.dice("Umbral quitado."), nil
	}
	// Sin `blocks`: que una unión se bloquee lo enciende una persona, en los ajustes del proyecto.
	body := analysisThreshold{Kind: in.Kind, Tool: in.Tool, Level: in.Level, Min: in.Min, Trunk: in.Trunk}
	if err := s.call(ctx, http.MethodPut, path, body, nil); err != nil {
		return "", err
	}
	return s.dice("Umbral guardado: se enseña en las propuestas y no bloquea. Encender que bloquee es cosa de una persona, en Ajustes → Cambios → Análisis."), nil
}

type analysisFollowInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Follow  bool   `json:"follow" jsonschema:"true: avisarme cuando baje la cobertura o aparezcan errores nuevos; false: dejar de avisar"`
}

func (s *session) followAnalysis(ctx context.Context, in analysisFollowInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodPut, base+"/analysis/follow", map[string]bool{"follow": in.Follow}, nil); err != nil {
		return "", err
	}
	if in.Follow {
		return s.dice("Avisos encendidos para tu cuenta: salen en la bandeja."), nil
	}
	return s.dice("Avisos apagados para tu cuenta."), nil
}

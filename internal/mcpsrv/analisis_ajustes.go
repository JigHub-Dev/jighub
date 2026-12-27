package mcpsrv

// Ajustes de análisis (GET y PUT …/analysis/settings, lo de `jh analisis ajustes`) y borrar un informe (DELETE
// …/analysis/reports/{id}). Quién puede lo decide la API: un agente aprieta los umbrales pero no los afloja, y no borra un
// informe que cuente para uno.

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type analysisSettingsInput struct {
	textInput
	Project      string  `json:"project" jsonschema:"org/proyecto"`
	GateSeverity *string `json:"gate_severity,omitempty" jsonschema:"desde qué gravedad un resultado nuevo impide entrar: critical, high, medium, low o none (sin umbral)"`
	GateCoverage *int    `json:"gate_coverage,omitempty" jsonschema:"cobertura mínima de las líneas tocadas, de 0 (sin mínimo) a 100"`
	Notify       *bool   `json:"notify,omitempty" jsonschema:"avisar a quien mantiene de un resultado de seguridad grave"`
	GateAll      *bool   `json:"gate_all,omitempty" jsonschema:"true: cuenta todo lo abierto, no solo lo nuevo"`
	ETag         string  `json:"etag,omitempty" jsonschema:"al cambiar: el etag que dio al leer; si los ajustes ya son otros, no se escribe"`
}

type analysisSettings struct {
	GateSeverity string `json:"gate_severity"`
	GateCoverage int    `json:"gate_coverage"`
	Notify       bool   `json:"notify"`
	GateAll      bool   `json:"gate_all"`
}

type deleteAnalysisReportInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"el informe, como lo da analysis_reports"`
}

func registerAnalysisSettings(srv *mcp.Server, s *session) {
	add(srv, "analysis_settings", "Ajustes de análisis", "Lo que el análisis pide para entrar: sin campos lo lee; con ellos cambia solo esos (pide project.settings; un agente aprieta, no afloja). Cambiarlo, solo si te lo pidieron.", false, s.analysisSettings)
	add(srv, "delete_analysis_report", "Borrar un informe de análisis", "Borra un informe guardado; el de un agente va a la papelera del proyecto y no borra uno de una clase con umbral. Solo si te lo pidieron. Pide project.settings.", false, s.deleteAnalysisReport)
}

func (s *session) analysisSettings(ctx context.Context, in analysisSettingsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/analysis/settings"
	change := in.GateSeverity != nil || in.GateCoverage != nil || in.Notify != nil || in.GateAll != nil
	var severity string
	if in.GateSeverity != nil {
		switch severity = *in.GateSeverity; severity {
		case "none", "ninguna":
			severity = ""
		case "", "critical", "high", "medium", "low":
		default:
			return "", errors.New("«gate_severity» es critical, high, medium, low o none")
		}
	}
	var now analysisSettings
	mark, err := s.getTagged(ctx, path, &now)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if !change {
		t.line("etag: %s", mark)
		t.analysisSettings(now)
		var follow struct {
			Follow bool `json:"follow"`
		}
		if err := s.get(ctx, base+"/analysis/follow", &follow); err != nil {
			return "", err
		}
		if follow.Follow {
			t.line("%s", s.dice("Sigues sus avisos (follow_analysis)."))
		} else {
			t.line("%s", s.dice("No sigues sus avisos (follow_analysis)."))
		}
		return t.finish(), nil
	}
	// El PUT sustituye los cuatro: lo que no se diga sale de esta lectura, y la condición es la de ella.
	if in.GateSeverity != nil {
		now.GateSeverity = severity
	}
	if in.GateCoverage != nil {
		now.GateCoverage = *in.GateCoverage
	}
	if in.Notify != nil {
		now.Notify = *in.Notify
	}
	if in.GateAll != nil {
		now.GateAll = *in.GateAll
	}
	var saved analysisSettings
	if err := s.call(ifMatch(ctx, cmp.Or(in.ETag, mark)), http.MethodPut, path, now, &saved); err != nil {
		return "", staleError(err, "analysis_settings sin cambios")
	}
	t.line("%s", s.dice("Guardado."))
	t.analysisSettings(saved)
	return t.finish(), nil
}

// analysisSettings escribe los ajustes: son valores de jighub, no texto de nadie.
func (t *text) analysisSettings(a analysisSettings) {
	severity, coverage, counts, notify := "sin umbral", "sin mínimo", "solo lo nuevo", "no"
	if a.GateSeverity != "" {
		severity = t.inline(a.GateSeverity, 20) + " o más"
	}
	if a.GateCoverage > 0 {
		coverage = strconv.Itoa(a.GateCoverage) + " %"
	}
	if a.GateAll {
		counts = "todo lo abierto"
	}
	if a.Notify {
		notify = "sí"
	}
	t.line("Impide entrar: %s. Cobertura mínima: %s. Cuenta %s. Avisa a quien mantiene: %s.", severity, coverage, counts, notify)
}

func (s *session) deleteAnalysisReport(ctx context.Context, in deleteAnalysisReportInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return "", errors.New("«id» no es el identificador de un informe: míralo en analysis_reports")
	}
	if err := s.call(ctx, http.MethodDelete, base+"/analysis/reports/"+id.String(), nil, nil); err != nil {
		return "", err
	}
	return s.dice("Informe borrado."), nil
}

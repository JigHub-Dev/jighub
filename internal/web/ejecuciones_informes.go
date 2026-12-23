package web

import (
	"bytes"
	"strings"

	"jighub/internal/analysis"
	"jighub/internal/web/vistas/vcodigo"
)

// Los informes que una ejecución deja como archivo y que «Ver» resume: SARIF 2.1.0 y cobertura de Go o LCOV. Los leen los
// mismos analizadores (con sus topes) que reciben un informe por la API; aquí no se guarda nada.

const maxPeekRows = 200

func peekSARIF(data []byte) *vcodigo.PeekSARIF {
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) || !bytes.Contains(data, []byte(`"runs"`)) {
		return nil
	}
	tools, err := analysis.ParseSARIF(bytes.NewReader(data), "")
	if err != nil {
		return nil
	}
	out := &vcodigo.PeekSARIF{}
	for _, t := range tools {
		out.Outside += t.Omitted + t.Unplaced
		for _, r := range t.Results {
			out.Total++
			if len(out.Rows) < maxPeekRows {
				out.Rows = append(out.Rows, vcodigo.PeekFinding{Tool: t.Name, Level: r.Level, Rule: r.RuleID, Path: r.Path, Line: int(r.Line), Message: r.Message})
			}
		}
	}
	return out
}

func peekCoverage(data []byte) *vcodigo.PeekCoverage {
	text := string(data[:min(len(data), 4096)])
	format := ""
	switch {
	case strings.HasPrefix(text, "mode: "):
		format = analysis.FormatGo
	case strings.HasPrefix(text, "TN:") || strings.HasPrefix(text, "SF:"):
		format = analysis.FormatLCOV
	default:
		return nil
	}
	c, err := analysis.ParseCoverage(bytes.NewReader(data), format, "")
	if err != nil || len(c.Files) == 0 {
		return nil
	}
	out := &vcodigo.PeekCoverage{Total: c.Total, Covered: c.Covered, Files: c.Files}
	if len(out.Files) > maxPeekRows {
		out.Files, out.Cut = out.Files[:maxPeekRows], true
	}
	return out
}

package web

import (
	"bytes"
	"strconv"
	"strings"

	"jighub/internal/analysis"
)

// Los informes que una ejecución deja como archivo y que «Ver» resume: SARIF 2.1.0 y cobertura de Go o LCOV. Los leen los
// mismos analizadores (con sus topes) que reciben un informe por la API; aquí no se guarda nada.

const maxPeekRows = 200

// PeekFinding es un resultado de un SARIF.
type PeekFinding struct {
	Tool, Level, Rule, Path, Message string
	Line                             int
}

// PeekSARIF es el resumen de un SARIF.
type PeekSARIF struct {
	Total, Outside int // Outside: sin una ruta del proyecto o por encima de los topes
	Rows           []PeekFinding
}

// PeekCoverage es el resumen de un informe de cobertura.
type PeekCoverage struct {
	Total, Covered int64
	Files          []analysis.FileCover
	Cut            bool
}

// coveragePercent es la parte cubierta, con un decimal.
func coveragePercent(covered, total int64) string {
	if total <= 0 {
		return "0 %"
	}
	tenths := covered * 1000 / total
	return strconv.FormatInt(tenths/10, 10) + "," + strconv.FormatInt(tenths%10, 10) + " %"
}

func peekSARIF(data []byte) *PeekSARIF {
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) || !bytes.Contains(data, []byte(`"runs"`)) {
		return nil
	}
	tools, err := analysis.ParseSARIF(bytes.NewReader(data), "")
	if err != nil {
		return nil
	}
	out := &PeekSARIF{}
	for _, t := range tools {
		out.Outside += t.Omitted + t.Unplaced
		for _, r := range t.Results {
			out.Total++
			if len(out.Rows) < maxPeekRows {
				out.Rows = append(out.Rows, PeekFinding{Tool: t.Name, Level: r.Level, Rule: r.RuleID, Path: r.Path, Line: int(r.Line), Message: r.Message})
			}
		}
	}
	return out
}

func peekCoverage(data []byte) *PeekCoverage {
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
	out := &PeekCoverage{Total: c.Total, Covered: c.Covered, Files: c.Files}
	if len(out.Files) > maxPeekRows {
		out.Files, out.Cut = out.Files[:maxPeekRows], true
	}
	return out
}

// peekPlace es la dirección de una línea en el código del @N de la ejecución.
func peekPlace(l codeLinks, path string, line int) string {
	if line <= 0 {
		return l.File(path)
	}
	return l.File(path) + "#L" + strconv.Itoa(line)
}

func peekPlaceLabel(path string, line int) string {
	if line <= 0 {
		return path
	}
	return path + ":" + strconv.Itoa(line)
}

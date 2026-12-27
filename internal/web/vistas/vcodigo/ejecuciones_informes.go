package vcodigo

import (
	"context"
	"jighub/internal/analysis"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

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
func CoveragePercent(covered, total int64) string {
	return CoveragePercentIn(idioma.Con(context.Background(), string(idioma.ES)), covered, total)
}

// CoveragePercentIn es CoveragePercent en el idioma de ctx.
func CoveragePercentIn(ctx context.Context, covered, total int64) string {
	if total <= 0 {
		return textos.CodigoAnalisisPorciento.T(ctx, "0")
	}
	tenths := covered * 1000 / total
	sep := "."
	if idioma.Actual(ctx) == idioma.ES {
		sep = ","
	}
	return textos.CodigoAnalisisPorciento.T(ctx, strconv.FormatInt(tenths/10, 10)+sep+strconv.FormatInt(tenths%10, 10))
}

// peekPlace es la dirección de una línea en el código del @N de la ejecución.
func peekPlace(l vbase.CodeLinks, path string, line int) string {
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

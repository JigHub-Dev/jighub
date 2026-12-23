package web

// «Cobertura de lo cambiado» en la página de un @N: de las líneas que añade, cuántas cubren los informes enviados sobre ese
// @N y cuáles quedaron sin cubrir (docs/diseno/RESULTADOS-DE-ANALISIS.md). No se guarda: se cruza al mirar con el diff.

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"jighub/internal/analysis"
	"jighub/internal/difftext"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

const (
	// analysisChangedFiles es de cuántos archivos con cobertura se pide el diff al pintar un cambio.
	analysisChangedFiles = 50
	// analysisChangedRanges es cuántos tramos sin cubrir se escriben por archivo.
	analysisChangedRanges = 12
)

// changedCoverage cruza la cobertura de tx con las líneas que añade; nil si no se envió cobertura o no mide ninguna.
func (s *Server) changedCoverage(ctx context.Context, p store.Project, reports []analysis.Report, tx uint64, changed []string) (*vbase.ChangedCoverage, error) {
	ids := analysis.IDs(reports, analysis.KindCoverage, func(x analysis.Report) bool { return x.Tx == tx })
	if len(ids) == 0 || len(changed) == 0 {
		return nil, nil
	}
	files, err := s.analysis.Files(ctx, p.ID, ids, changed, false, 4*analysisChangedFiles+1, 0)
	if err != nil {
		return nil, err
	}
	out := &vbase.ChangedCoverage{Partial: len(files) > 4*analysisChangedFiles}
	files = files[:min(len(files), 4*analysisChangedFiles)]
	added := map[string][]int32{}
	var order []string
	for _, f := range files {
		if _, seen := added[f.Path]; seen {
			continue
		}
		if len(order) >= analysisChangedFiles {
			out.Partial = true
			continue
		}
		d, err := s.jd.DiffPath(ctx, p.JigdProject, tx, f.Path)
		if err != nil {
			return nil, err
		}
		added[f.Path] = nil
		for _, x := range d.Files {
			if x.Path == f.Path && !x.Binary {
				added[f.Path] = difftext.Added(x.Diff)
			}
		}
		order = append(order, f.Path)
	}
	out.Covered, out.Total = analysis.AddedTotals(files, added)
	if out.Total == 0 {
		return nil, nil
	}
	for _, path := range order {
		if gap, ok := changedGap(path, added[path], files); ok {
			out.Gaps = append(out.Gaps, gap)
		}
	}
	return out, nil
}

// changedGap son las líneas añadidas de path que algún informe mide y ninguno cubre.
func changedGap(path string, added []int32, files []analysis.File) (vbase.ChangedGap, bool) {
	merged := analysis.File{Path: path}
	for _, f := range files {
		if f.Path == path {
			merged.Hit = append(merged.Hit, f.Hit...)
			merged.Miss = append(merged.Miss, f.Miss...)
		}
	}
	miss := analysis.OnlyAdded(merged, analysis.Without(added, merged.Hit)).Miss
	if len(miss) < 2 {
		return vbase.ChangedGap{}, false
	}
	var parts []string
	for i := 0; i+1 < len(miss) && len(parts) < analysisChangedRanges; i += 2 {
		part := strconv.Itoa(int(miss[i]))
		if miss[i+1] != miss[i] {
			part += "-" + strconv.Itoa(int(miss[i+1]))
		}
		parts = append(parts, part)
	}
	if len(miss) > 2*analysisChangedRanges {
		parts = append(parts, "…")
	}
	return vbase.ChangedGap{Path: path, Line: int(miss[0]), Lines: strings.Join(parts, ", ")}, true
}

// logChanged deja dicho por qué un cambio salió sin la cuenta: el resto del panel se pinta igual.
func logChanged(ctx context.Context, project string, err error) {
	slog.ErrorContext(ctx, "análisis: no se pudo cruzar la cobertura con el cambio", "proyecto", project, "error", err)
}

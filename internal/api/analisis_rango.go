package api

// `range=@A..@B` en los resultados y la cobertura de análisis: lo que dicen los informes hechos dentro del rango sobre los
// archivos que el rango cambió. Por herramienta y categoría vale el informe del @N más alto de (A, B]; las líneas son las de ese
// @N, que va en cada fila.

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/analysis"
	"jighub/internal/campoerr"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// parseAnalysisRange lee `@A..@B` (las arrobas son opcionales), con A < B.
func parseAnalysisRange(raw string) (from, to uint64, ok bool) {
	x, y, found := strings.Cut(raw, "..")
	if !found {
		return 0, 0, false
	}
	from, errFrom := strconv.ParseUint(strings.TrimPrefix(x, "@"), 10, 63)
	to, errTo := strconv.ParseUint(strings.TrimPrefix(y, "@"), 10, 63)
	return from, to, errFrom == nil && errTo == nil && from < to
}

// reportsInRange elige, por herramienta y categoría, el informe de esa clase con el @N más alto de (from, to].
func reportsInRange(all []analysis.Report, kind, tool string, from, to uint64) []uuid.UUID {
	best := map[[2]string]analysis.Report{}
	for _, x := range all {
		if x.Kind != kind || x.Tx <= from || x.Tx > to || tool != "" && x.Tool != tool {
			continue
		}
		key := [2]string{x.Tool, x.Category}
		if x.Tx > best[key].Tx {
			best[key] = x
		}
	}
	out := []uuid.UUID{}
	for _, x := range all {
		if best[[2]string{x.Tool, x.Category}].ID == x.ID {
			out = append(out, x.ID)
		}
	}
	return out
}

// analysisRange da los informes y los archivos del rango pedido; only deja solo ese archivo. Sin archivos no hay nada que
// enseñar (una lista vacía no filtra: quien llama contesta vacío). Con falso ya contestó.
func (a *API) analysisRange(w http.ResponseWriter, r *http.Request, p store.Project, kind, only string) (ids []uuid.UUID, paths []string, good bool) {
	q := r.URL.Query()
	from, to, ok := parseAnalysisRange(q.Get("range"))
	if !ok || q.Get("tx") != "" {
		failDetails(w, http.StatusBadRequest, "invalid_request", "`range` es @A..@B con A menor que B, y no va con `tx`.",
			campoerr.Dato{Field: "range", Expected: "@A..@B con A menor que B, y sin tx"})
		return nil, nil, false
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "No se puede preguntar a jig por los archivos del rango.")
		return nil, nil, false
	}
	if !a.landExists(r.Context(), p, to) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return nil, nil, false
	}
	all, err := a.t.Analysis.Reports(r.Context(), p.ID)
	if err != nil {
		failAnalysis(w, err)
		return nil, nil, false
	}
	ids = reportsInRange(all, kind, q.Get("tool"), from, to)
	if len(ids) == 0 {
		return ids, nil, true
	}
	d, err := a.t.JD.DiffLight(r.Context(), p.JigdProject, jigd.RangeSpec(from, to), "")
	if err != nil {
		fail(w, http.StatusBadGateway, "upstream_error", "jig no pudo decir qué archivos cambió el rango.")
		return nil, nil, false
	}
	for _, f := range d.Files {
		if f.Op != "delete" && (only == "" || f.Path == only) {
			paths = append(paths, f.Path)
		}
	}
	return ids, paths, true
}

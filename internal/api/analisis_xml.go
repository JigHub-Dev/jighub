package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"jighub/internal/analysis"
	"jighub/internal/campoerr"
	"jighub/internal/store"
)

// matchWait es lo que se espera a jig mientras se lista el árbol para casar las rutas de un informe.
const matchWait = time.Minute

// xmlCoverage lee un informe Cobertura o JaCoCo y casa sus rutas con los archivos de ese @N. Con falso ya contestó.
func (a *API) xmlCoverage(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64, body io.Reader, format, strip, folder string, added ...string) (analysis.Coverage, bool) {
	var none analysis.Coverage
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Este servidor no puede leer el árbol del proyecto para casar las rutas.")
		return none, false
	}
	report, err := analysis.ParseXML(body, format)
	if err != nil {
		failAnalysis(w, err)
		return none, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), matchWait)
	defer cancel()
	files, err := analysis.TreeFiles(folder, func(dir string) ([]analysis.Node, error) {
		t, err := a.t.JD.Tree(ctx, p.JigdProject, tx, dir)
		if err != nil {
			return nil, err
		}
		out := make([]analysis.Node, len(t.Entries))
		for i, e := range t.Entries {
			out[i] = analysis.Node{Path: e.Path, Dir: e.Kind == "dir", File: e.Kind == "file"}
		}
		return out, nil
	})
	if errors.Is(err, analysis.ErrTreeTooBig) {
		failDetails(w, http.StatusRequestEntityTooLarge, "too_large", err.Error(), campoerr.Dato{Field: "source_root", Expected: "la carpeta del informe"})
		return none, false
	}
	if err != nil {
		a.failJD(w, err)
		return none, false
	}
	if len(added) > 0 {
		known := make(map[string]bool, len(files))
		for _, f := range files {
			known[f] = true
		}
		for _, f := range added {
			if !known[f] && (folder == "" || strings.HasPrefix(f, strings.TrimSuffix(folder, "/")+"/")) {
				files = append(files, f)
			}
		}
	}
	cov, err := report.Match(files, strip, folder)
	if err != nil {
		failAnalysis(w, err)
		return none, false
	}
	return cov, true
}

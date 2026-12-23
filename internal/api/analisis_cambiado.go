package api

// `changed=true&tx=N` en la cobertura de análisis: de cada archivo, solo las líneas que @N añadió, con las que quedaron sin
// cubrir. Es lo que un agente necesita para escribir las pruebas que le faltan a su cambio.

import (
	"net/http"

	"jighub/internal/campoerr"
	"jighub/internal/difftext"
	"jighub/internal/store"
)

// analysisChangedLines son los archivos con texto que @tx dejó (o solo el de only) y cómo pedir las líneas que añadió a cada
// uno: el diff de un archivo se pide cuando su cobertura va en la página. Con falso ya contestó.
func (a *API) analysisChangedLines(w http.ResponseWriter, r *http.Request, p store.Project, only string) (paths []string, added func(string) ([]int32, error), good bool) {
	tx, good := txQuery(w, r)
	if !good {
		return nil, nil, false
	}
	if tx == 0 || r.URL.Query().Get("range") != "" {
		failDetails(w, http.StatusBadRequest, "invalid_request", "`changed=true` pide `tx` y no va con `range`.",
			campoerr.Dato{Field: "changed", Expected: "con tx y sin range"})
		return nil, nil, false
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "No se puede preguntar a jig por las líneas del cambio.")
		return nil, nil, false
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return nil, nil, false
	}
	d, err := a.t.JD.DiffLight(r.Context(), p.JigdProject, tx, "")
	if err != nil {
		a.failJD(w, err)
		return nil, nil, false
	}
	// El texto de la primera respuesta solo vale si llegó entera: si no, un archivo puede venir a medias.
	text := map[string]string{}
	for _, f := range d.Files {
		if f.Op == "delete" || f.Binary || only != "" && f.Path != only {
			continue
		}
		paths = append(paths, f.Path)
		if d.Next == nil {
			text[f.Path] = f.Diff
		}
	}
	return paths, func(path string) ([]int32, error) {
		diff := text[path]
		if diff == "" {
			one, err := a.t.JD.DiffPath(r.Context(), p.JigdProject, tx, path)
			if err != nil {
				return nil, err
			}
			for _, f := range one.Files {
				if f.Path == path {
					diff = f.Diff
				}
			}
		}
		return difftext.Added(diff), nil
	}, true
}

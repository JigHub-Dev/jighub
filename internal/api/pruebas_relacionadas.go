package api

// GET …/related-tests: qué archivos de pruebas van con unos archivos, por convención de nombres y por lo que importan
// (internal/contexto). No ejecuta nada ni sabe qué cubre cada prueba.

import (
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/contexto"
)

type relatedTestsJSON struct {
	Tx uint64 `json:"tx"`
	// Paths son los archivos mirados: las carpetas pedidas, cambiadas por su código.
	Paths []string        `json:"paths"`
	Tests []contexto.Test `json:"tests"`
	// Untested son los de código de los que no se halló ninguna prueba.
	Untested  []string `json:"untested"`
	Truncated bool     `json:"truncated,omitempty"`
	Partial   bool     `json:"partial,omitempty"` // no se miraron las importaciones de todas las pruebas
}

func init() {
	docs["GET "+projectGroup+"/related-tests"] = opDoc{Tag: tCodigo, Summary: "Pruebas que van con unos archivos", Perm: authz.ProjectRead, Resp: relatedTestsJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Required: true, Desc: "Un archivo o una carpeta. Se puede repetir (hasta 20); el archivo puede no existir todavía."}, pRef},
		Desc: "Los archivos de pruebas de lo que vas a tocar, con la razón más fuerte de cada uno: `nombre` (se llama como él), `dentro` (el propio archivo las lleva, en Rust), `importa` (lo importa o importa su paquete) o `carpeta` (está en su carpeta o en la de pruebas de su módulo). " +
			"Es por convención: jighub no ejecuta nada ni sabe qué cubre cada una. `untested` son los de código sin ninguna."}
}

// contextFiles es la lista de archivos como la pide internal/contexto.
func contextFiles(files []codesearch.File) []contexto.File {
	out := make([]contexto.File, len(files))
	for i, f := range files {
		out[i] = contexto.File{Path: f.Path, Size: f.Size}
	}
	return out
}

// queryPaths lee `path` (repetible, hasta most). Con falso ya contestó.
func queryPaths(w http.ResponseWriter, r *http.Request, least, most int) ([]string, bool) {
	raw := r.URL.Query()["path"]
	if len(raw) < least || len(raw) > most {
		fail(w, http.StatusBadRequest, "invalid_request", "path va de "+strconv.Itoa(least)+" a "+strconv.Itoa(most)+" veces.")
		return nil, false
	}
	var out []string
	for _, v := range raw {
		p, valid := cleanPath(v)
		if !valid || p == "" || len(p) > 1024 {
			fail(w, http.StatusBadRequest, "invalid_request", "path debe ser un archivo o una carpeta del proyecto.")
			return nil, false
		}
		out = append(out, p)
	}
	return out, true
}

func (a *API) relatedTests(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	paths, good := queryPaths(w, r, 1, contexto.MaxTargets)
	if !good {
		return
	}
	r, good = a.markerRefs(w, r, p, "ref")
	if !good {
		return
	}
	tx, _, good := refParam(w, r)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	snap, held, done, good := a.fileList(w, r, p, tx)
	if !good {
		return
	}
	defer done()
	ctx := held.Context()
	read := func(path string, max int) ([]byte, bool) {
		b, info, err := a.t.JD.ReadHead(ctx, p.JigdProject, snap.Tx, path, int64(max))
		if err != nil {
			return nil, false
		}
		return b, int64(len(b)) >= info.Size
	}
	files := contextFiles(snap.Files)
	targets, cut := contexto.Expand(files, paths)
	found := contexto.RelatedTests(files, targets, read)
	out := relatedTestsJSON{Tx: snap.Tx, Paths: targets, Tests: found.Tests, Untested: found.Untested, Truncated: cut || found.Truncated, Partial: found.Partial}
	if out.Tests == nil {
		out.Tests = []contexto.Test{}
	}
	if out.Untested == nil {
		out.Untested = []string{}
	}
	ok(w, out)
}

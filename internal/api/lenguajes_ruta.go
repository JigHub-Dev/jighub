package api

// GET …/languages: en qué lenguajes está escrito un proyecto o una de sus carpetas, con el mismo reparto que la barra de la
// portada (internal/lenguajes). Sale de la lista de archivos del @N: no lee contenidos.

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/lenguajes"
	"jighub/internal/store"
)

// maxLanguages es cuántos se dan por separado; los demás van en «Otros».
const maxLanguages = 20

type languageJSON struct {
	Name    string  `json:"name"`
	Bytes   int64   `json:"bytes"`
	Files   int     `json:"files"`
	Percent float64 `json:"percent"`
}

type languagesJSON struct {
	Tx        uint64         `json:"tx"`
	Path      string         `json:"path"`
	Languages []languageJSON `json:"languages"`
}

func init() {
	docs["GET "+projectGroup+"/languages"] = opDoc{Tag: tCodigo, Summary: "Lenguajes de un proyecto o una carpeta", Perm: authz.ProjectRead, Resp: languagesJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Desc: "Carpeta; sin ella, el proyecto entero."}, pRef},
		Desc:  "Bytes, archivos y porcentaje de cada lenguaje en la punta o en `ref`. No cuentan binarios, dependencias, código generado, lockfiles, documentación ni datos."}
}

func (a *API) languages(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	dir, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid {
		fail(w, http.StatusBadRequest, "invalid_request", "path debe ser una carpeta del proyecto.")
		return
	}
	r, good = a.markerRefs(w, r, p, "ref") // marcadores_ref.go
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
	snap, r, done, good := a.fileList(w, r, p, tx)
	if !good {
		return
	}
	defer done()
	out := languagesJSON{Tx: snap.Tx, Path: dir, Languages: []languageJSON{}}
	sum, found := breakdown(snap.Files, dir, a.attributesAt(r.Context(), p, snap))
	codesearch.Leave(r.Context())
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No hay ninguna carpeta con ese nombre en ese cambio.")
		return
	}
	for _, x := range lenguajes.Partes(sum, maxLanguages) {
		out.Languages = append(out.Languages, languageJSON{Name: x.Nombre, Bytes: x.Bytes, Files: x.Archivos, Percent: math.Round(x.Porcentaje*10) / 10})
	}
	ok(w, out)
}

// attributesAt lee el .gitattributes de la raíz, si lo hay: lo que el proyecto corrige del reparto.
func (a *API) attributesAt(ctx context.Context, p store.Project, snap *codesearch.Snapshot) lenguajes.Atributos {
	for _, f := range snap.Files {
		if f.Path == lenguajes.ArchivoAtributos {
			b, _, err := a.t.JD.ReadHead(ctx, p.JigdProject, snap.Tx, f.Path, lenguajes.MaxAtributos)
			if err != nil {
				slog.WarnContext(ctx, "lenguajes: no se pudo leer .gitattributes", "proyecto", p.Slug, "error", err)
				break
			}
			return lenguajes.LeerAtributos(b)
		}
	}
	return lenguajes.Atributos{}
}

// breakdown suma los archivos de dir ("" es todo). found dice si la carpeta existe.
func breakdown(files []codesearch.File, dir string, attrs lenguajes.Atributos) (sum lenguajes.Desglose, found bool) {
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	found = dir == ""
	for _, f := range files {
		rel, in := strings.CutPrefix(f.Path, prefix)
		if !in {
			continue
		}
		found = true
		if lang, counts := attrs.Clasificar(f.Path, rel, f.Size); counts {
			sum.Sumar(lang, f.Size)
		}
	}
	return sum, found
}

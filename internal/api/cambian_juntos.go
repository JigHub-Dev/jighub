package api

// GET …/related-files: qué archivos suelen cambiar junto con uno o varios (internal/juntos).

import (
	"log/slog"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/juntos"
	"jighub/internal/rls"
)

// relatedFiles es cuántos se dan.
const relatedFiles = 10

type relatedFileJSON struct {
	Path     string `json:"path"`
	With     string `json:"with"`     // con cuál de los preguntados va
	Together int    `json:"together"` // en cuántos de los cambios de with
	Of       int    `json:"of"`       // de cuántos cambios de with
	LastTx   uint64 `json:"last_tx"`
}

type relatedFilesJSON struct {
	Tx      uint64            `json:"tx"`
	Paths   []string          `json:"paths"`
	Changes int               `json:"changes"` // cambios de esos archivos sobre los que se calculó
	Files   []relatedFileJSON `json:"files"`
}

func init() {
	docs["GET "+projectGroup+"/related-files"] = opDoc{Tag: tCodigo, Summary: "Archivos que suelen cambiar junto con otros", Perm: authz.ProjectRead, Resp: relatedFilesJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Required: true, Desc: "El archivo. Se puede repetir (hasta 40): los que vas a entrar."}, pRef},
		Desc:  "Los archivos que más veces entraron en el mismo cambio que los pedidos, entre los últimos 100 de cada uno (sin contar los cambios de más de 40 archivos). Solo los que existen hoy, no pedidos, y coincidieron al menos dos veces; con varios `path`, además, en la mitad o más de los cambios de `with`: es lo que quizá falta. Solo principal."}
}

func (a *API) relatedFiles(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	raw := r.URL.Query()["path"]
	if len(raw) == 0 || len(raw) > juntos.MaxPaths {
		fail(w, http.StatusBadRequest, "invalid_request", "path va de 1 a "+strconv.Itoa(juntos.MaxPaths)+" veces.")
		return
	}
	var paths []string
	for _, v := range raw {
		path, valid := cleanPath(v)
		if !valid || path == "" {
			fail(w, http.StatusBadRequest, "invalid_request", "path debe ser un archivo del proyecto.")
			return
		}
		paths = append(paths, path)
	}
	r, good = a.markerRefs(w, r, p, "ref") // marcadores_ref.go
	if !good {
		return
	}
	tx, _, good := refParam(w, r)
	if !good {
		return
	}
	if a.t.JD == nil || a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	ctx := rls.WithOrg(r.Context(), p.OrgID)
	tip, good := a.pathIndexReady(w, ctx, p)
	if !good {
		return
	}
	if tx == 0 {
		tx = tip
	}
	share := 0
	if len(paths) > 1 {
		share = 50
	}
	res, err := juntos.With(ctx, a.t.SearchDB, juntos.Query{Project: p.ID, Paths: paths, Tx: tx, Share: share, Limit: relatedFiles})
	if err != nil {
		slog.ErrorContext(ctx, "API: no se pudo ver qué cambia junto", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo mirar la historia.")
		return
	}
	out := relatedFilesJSON{Tx: tx, Paths: paths, Changes: res.Changes, Files: []relatedFileJSON{}}
	for _, f := range res.Files {
		out.Files = append(out.Files, relatedFileJSON{Path: f.Path, With: f.With, Together: f.Together, Of: f.Of, LastTx: f.LastTx})
	}
	ok(w, out)
}

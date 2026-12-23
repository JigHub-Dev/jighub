package api

// GET y PUT …/changes/{tx}/viewed: los archivos de un @N que quien pregunta marcó como vistos, las mismas marcas que la
// pestaña Archivos de la web. Es personal: pide identificarse y nunca enseña lo de otra cuenta.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/review"
	"jighub/internal/store"
)

// maxChangeViewedPaths es lo que se marca nombrando rutas de una vez, como en las propuestas.
const maxChangeViewedPaths = 1000

type changeViewedJSON struct {
	Tx     uint64           `json:"tx"`
	Viewed int              `json:"viewed"`
	Total  int              `json:"total"`
	Files  []viewedFileJSON `json:"files"`
}

type changeViewedIn struct {
	Paths  []string `json:"paths,omitempty"`
	All    bool     `json:"all,omitempty"`    // todos los del cambio, sin nombrarlos
	Viewed *bool    `json:"viewed,omitempty"` // sin mandarlo, se marcan; false los desmarca
}

// changeFileHashes son las rutas del @N en orden y la huella del diff de cada una. Sale del mismo diff que usa la web, así que
// lo marcado en un sitio se ve en el otro.
func (a *API) changeFileHashes(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64) (*http.Request, []string, map[string]string, bool) {
	if a.t.Reviews == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las marcas de visto no están disponibles aquí.")
		return r, nil, nil, false
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return r, nil, nil, false
	}
	r, good := a.heavy(w, r, diffMemory)
	if !good {
		return r, nil, nil, false
	}
	d, err := a.t.JD.DiffLight(r.Context(), p.JigdProject, tx, "")
	if err != nil {
		a.failJD(w, err)
		return r, nil, nil, false
	}
	paths := make([]string, len(d.Files))
	hashes := make(map[string]string, len(d.Files))
	for i, f := range d.Files {
		paths[i] = f.Path
		hashes[f.Path] = review.DiffHash(review.FileDiff{Op: f.Op, Path: f.Path, OldPath: f.OldPath, Note: f.Note, Added: f.Added, Removed: f.Removed, Binary: f.Binary, Diff: f.Diff})
	}
	return r, paths, hashes, true
}

func (a *API) writeChangeViewed(w http.ResponseWriter, r *http.Request, c caller, cp conv.Project, tx uint64, paths []string, hashes map[string]string) {
	seen, err := a.t.Reviews.Viewed(r.Context(), cp, c.actor.ID, tx)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que has visto.")
		return
	}
	out := changeViewedJSON{Tx: tx, Total: len(paths), Files: make([]viewedFileJSON, 0, len(paths))}
	for _, path := range paths {
		viewed := seen[path] == hashes[path]
		if viewed {
			out.Viewed++
		}
		out.Files = append(out.Files, viewedFileJSON{Path: path, Viewed: viewed})
	}
	ok(w, out)
}

func (a *API) changeViewedGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	r, paths, hashes, good := a.changeFileHashes(w, r, p, tx)
	if !good {
		return
	}
	a.writeChangeViewed(w, r, c, cp, tx, paths, hashes)
}

func (a *API) changeViewedPut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	var in changeViewedIn
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Paths) > maxChangeViewedPaths {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Se marcan hasta 1000 archivos de una vez.")
		return
	}
	if !in.All && len(in.Paths) == 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di qué archivos: `paths` o `all`.")
		return
	}
	r, paths, hashes, good := a.changeFileHashes(w, r, p, tx)
	if !good {
		return
	}
	viewed := in.Viewed == nil || *in.Viewed
	marked := in.Paths
	if in.All {
		marked = paths
	}
	for _, path := range marked { // una ruta que el cambio no toca no marca ninguna
		if viewed && hashes[path] == "" {
			fail(w, http.StatusUnprocessableEntity, "invalid", "«"+path+"» no está en ese cambio.")
			return
		}
	}
	for _, path := range marked {
		if err := a.t.Reviews.SetViewed(r.Context(), cp, c.actor.ID, tx, path, hashes[path], viewed); err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar lo que has visto. Reintenta.")
			return
		}
	}
	a.writeChangeViewed(w, r, c, cp, tx, paths, hashes)
}

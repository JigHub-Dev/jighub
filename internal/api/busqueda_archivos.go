package api

import (
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// GET …/files: buscar archivos de un proyecto por su nombre o su ruta («ir a archivo»), sin recorrer carpeta a carpeta. No lee
// contenidos: es la lista de archivos del @N, con el mismo hueco, memoria y cuota que la búsqueda de texto.

type namedFileJSON struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	LastTx uint64 `json:"last_tx"`
}

type fileSearchJSON struct {
	Tx    uint64          `json:"tx"`
	Trunk string          `json:"trunk,omitempty"` // con ref=tronco@N
	Total int             `json:"total"`           // archivos que cumplen; files trae los más probables
	Files []namedFileJSON `json:"files"`
	Next  string          `json:"next,omitempty"` // con solo filtros: va en `after` para seguir el listado
}

func init() {
	docs["GET "+projectGroup+"/files"] = opDoc{Tag: tCodigo, Summary: "Buscar archivos por nombre", Perm: authz.ProjectRead, Resp: fileSearchJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Required: true, Desc: "Palabras que debe llevar la ruta (con `*` o `?`, un patrón: `*_test.go`) y los filtros `ruta:`, `-ruta:` y `lenguaje:`."},
			{Name: "ref", In: "query", Type: "string", Desc: "El @N o marcador en el que buscar; en otro tronco, `tronco@N` o `tronco@tip`. Sin él, la punta."}, pLimit, {Name: "after", In: "query", Type: "string", Desc: "Con solo filtros: sigue el listado después de esa ruta (el `next` anterior)."}},
		Desc: "Los archivos más probables primero: el nombre antes que la carpeta, lo escrito a mano antes que lo generado. `total` dice cuántos cumplen. Con solo filtros (`ruta:src/**`) es el listado de todo lo que cumple, por orden de ruta, de `limit` en `limit` (`next`, `after`): sirve para listar un árbol entero. No lee contenidos (para eso, `search/code`)."}
}

func (a *API) fileSearch(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda de archivos no está disponible.")
		return
	}
	var tx uint64
	trunk, at := splitTrunkRef(r.URL.Query().Get("ref"))
	if trunk != "" {
		if tx, good = a.trunkPoint(w, r.Context(), p.JigdProject, trunk, at); !good {
			return
		}
		r = r.WithContext(jigd.WithTrunk(r.Context(), trunk))
	} else {
		r, good = a.markerRefs(w, r, p, "ref") // marcadores_ref.go
		if !good {
			return
		}
		if tx, _, good = refParam(w, r); !good {
			return
		}
	}
	limit := 30
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > codesearch.MaxNamed {
			fail(w, http.StatusBadRequest, "invalid_request", "limit va de 1 a "+strconv.Itoa(codesearch.MaxNamed)+".")
			return
		}
		limit = n
	}
	query, err := codesearch.ParseNames(r.URL.Query().Get("q"))
	if err != nil {
		a.failCodeSearch(w, r, err)
		return
	}
	snap, r, done, good := a.fileList(w, r, p, tx)
	if !good {
		return
	}
	defer done()
	ask := limit
	if len(query.Words) == 0 { // listado: una de más dice si sigue
		query.After, ask = r.URL.Query().Get("after"), limit+1
	}
	hits, total, err := codesearch.Named(r.Context(), snap.Files, query, ask)
	codesearch.Leave(r.Context())
	if err != nil {
		a.failCodeSearch(w, r, err)
		return
	}
	out := fileSearchJSON{Tx: snap.Tx, Trunk: trunk, Total: total, Files: []namedFileJSON{}}
	if len(hits) > limit {
		hits = hits[:limit]
		out.Next = hits[limit-1].Path
	}
	for _, f := range hits {
		out.Files = append(out.Files, namedFileJSON{Path: f.Path, Size: f.Size, LastTx: f.LastTx})
	}
	ok(w, out)
}

// fileList toma el hueco y la memoria de una búsqueda y lee la lista de archivos de @tx (0: la punta). La petición que
// devuelve lleva el hueco en su contexto; done suelta las dos cosas. Si ok es falso, ya contestó.
func (a *API) fileList(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64) (snap *codesearch.Snapshot, held *http.Request, done func(), ok bool) {
	// El hueco antes que la memoria, como en la búsqueda de texto.
	ctx := codesearch.Enter(r.Context())
	leave := func() { codesearch.Leave(ctx) }
	if err := codesearch.Refused(ctx); err != nil {
		leave()
		a.failCodeSearch(w, r, err)
		return nil, nil, nil, false
	}
	held, good := a.heavy(w, r.WithContext(ctx), min(int64(codesearch.MemoryPerSearch), tope.Heavy.Max()))
	if !good {
		leave()
		return nil, nil, nil, false
	}
	root, err := a.t.JD.Tree(held.Context(), p.JigdProject, tx, "") // con tx 0 dice en qué @N está la punta
	if err != nil {
		leave()
		a.failJD(w, err)
		return nil, nil, nil, false
	}
	key := jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs)
	if t := jigd.TrunkOf(held.Context()); t != "" { // cada tronco tiene sus listas
		key += "|" + t
	}
	snap, release, err := codesearch.Read(held.Context(), a.t.JD, p.ID, key, p.JigdProject, root.Tx)
	if err != nil {
		leave()
	}
	switch {
	case errors.Is(err, codesearch.ErrListTooBig):
		fail(w, http.StatusUnprocessableEntity, "unsupported", "Este proyecto tiene demasiados archivos para leer su lista desde aquí.")
		return nil, nil, nil, false
	case errors.Is(err, codesearch.ErrListBusy):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "El servidor está ocupado con otros proyectos grandes. Vuelve a intentarlo en unos segundos.")
		return nil, nil, nil, false
	case err != nil:
		a.failJD(w, err)
		return nil, nil, nil, false
	}
	return snap, held, func() { release(); leave() }, true
}

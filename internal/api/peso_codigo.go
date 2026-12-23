package api

// `GET …/size`: cuánto pesa el código de la punta, por carpetas, y sus archivos más grandes (internal/index,
// docs/diseno/HISTORIA-Y-ARBOL.md). Solo principal.

import (
	"log/slog"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/index"
)

type weightEntryJSON struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Kind  string `json:"kind"` // file | dir
	Files int64  `json:"files"`
	Bytes int64  `json:"bytes"`
}

type largeFileJSON struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	LastTx uint64 `json:"last_tx"`
}

type weightJSON struct {
	Tx      uint64            `json:"tx"`
	Path    string            `json:"path"`
	Files   int64             `json:"files"`
	Bytes   int64             `json:"bytes"`
	Entries []weightEntryJSON `json:"entries"`
	Total   int64             `json:"entries_total"` // cuántas cosas hay dentro; entries trae las que más pesan
	Largest []largeFileJSON   `json:"largest"`
}

func init() {
	docs["GET "+projectGroup+"/size"] = opDoc{Tag: tCodigo, Summary: "Cuánto pesa el código", Public: true, Perm: authz.ProjectRead, Resp: weightJSON{},
		Query: []Param{pPath, {Name: "limit", In: "query", Type: "integer", Desc: "Cuántos archivos grandes (1 a 100); sin él, 20."}},
		Desc:  "De la punta de `principal`: archivos y bytes de la carpeta `path` (sin ella, todo), lo que pesa cada cosa de dentro (hasta 200, de más a menos) y los archivos más grandes. Cuenta lo que hay ahora, no la historia. 503 `index_pending` si el índice de rutas aún no está."}
}

func (a *API) codeSize(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rel, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > index.MaxLargest {
			fail(w, http.StatusBadRequest, "invalid_request", "limit va de 1 a "+strconv.Itoa(index.MaxLargest)+".")
			return
		}
		limit = n
	}
	if a.t.SearchDB == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	tip, good := a.pathIndexReady(w, r.Context(), p)
	if !good {
		return
	}
	found, err := index.TreeWeight(r.Context(), a.t.SearchDB, p.ID, rel, limit)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: peso del código", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo medir el código.")
		return
	}
	out := weightJSON{Tx: tip, Path: rel, Files: found.Files, Bytes: found.Bytes, Total: found.Total,
		Entries: []weightEntryJSON{}, Largest: []largeFileJSON{}}
	for _, e := range found.Entries {
		j := weightEntryJSON{Name: e.Name, Path: e.Name, Kind: "file", Files: e.Files, Bytes: e.Bytes}
		if rel != "" {
			j.Path = rel + "/" + e.Name
		}
		if e.Dir {
			j.Kind = "dir"
		}
		out.Entries = append(out.Entries, j)
	}
	for _, f := range found.Largest {
		out.Largest = append(out.Largest, largeFileJSON{Path: f.Path, Bytes: f.Size, LastTx: f.Tx})
	}
	ok(w, out)
}

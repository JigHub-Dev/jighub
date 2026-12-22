package api

// GET …/path-authors: a quién preguntar por un archivo o una carpeta (internal/autoria, docs/diseno/QUIEN-HA-TRABAJADO.md).

import (
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/autoria"
)

type pathAuthorJSON struct {
	Agent   string    `json:"agent"`
	Person  string    `json:"person,omitempty"`
	Changes int       `json:"changes"`
	LastTx  uint64    `json:"last_tx"`
	LastAt  time.Time `json:"last_at"`
}

type pathAuthorsJSON struct {
	Path    string           `json:"path"`
	Tx      uint64           `json:"tx"`
	Authors []pathAuthorJSON `json:"authors"`
	Looked  int64            `json:"looked"` // cambios mirados, los más nuevos
}

func (a *API) pathAuthors(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rel, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid || rel == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path: un archivo o una carpeta.")
		return
	}
	if a.t.SearchDB == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	tip, good := a.pathIndexReady(w, r.Context(), p)
	if !good {
		return
	}
	found, err := autoria.PathAuthors(r.Context(), a.t.SearchDB, p.ID, rel, int64(tip))
	if err != nil {
		slog.ErrorContext(r.Context(), "api: quién ha trabajado en una ruta", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return
	}
	out := pathAuthorsJSON{Path: rel, Tx: tip, Authors: []pathAuthorJSON{}}
	for _, x := range found {
		out.Looked = x.Looked
		out.Authors = append(out.Authors, pathAuthorJSON{Agent: x.Agent, Person: x.Human, Changes: x.Changes, LastTx: uint64(x.LastTx), LastAt: x.LastAt.UTC()})
	}
	ok(w, out)
}

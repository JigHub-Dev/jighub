package api

// `GET …/most-changed`: los archivos que más cambian (internal/autoria, docs/diseno/HISTORIA-Y-ARBOL.md). Solo principal.

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/autoria"
)

type hotFileJSON struct {
	Path    string `json:"path"`
	Changes int    `json:"changes"`
	Agents  int    `json:"agents"`
	Reverts int    `json:"reverts"`
	LastTx  uint64 `json:"last_tx"`
}

type hotFilesJSON struct {
	Tx    uint64        `json:"tx"`
	Days  int           `json:"days"`
	Path  string        `json:"path"`
	Files []hotFileJSON `json:"files"`
	// Truncated: hay más archivos con cambios que los que salen.
	Truncated bool `json:"truncated,omitempty"`
}

func init() {
	docs["GET "+projectGroup+"/most-changed"] = opDoc{Tag: tCodigo, Summary: "Lo que más cambia", Public: true, Perm: authz.ProjectRead, Resp: hotFilesJSON{},
		Query: []Param{pPath, {Name: "days", In: "query", Type: "integer", Desc: "La ventana, de 1 a 365 días; sin él, 30."},
			{Name: "limit", In: "query", Type: "integer", Desc: "Cuántos archivos (1 a 100); sin él, 20."}},
		Desc: "Los archivos de la punta de `principal` (dentro de `path`, si se da) con más cambios en la ventana: cuántos `@N` los tocaron, de cuántos agentes y cuántos fueron reversiones. Las importaciones no cuentan y se miran como mucho los últimos 20.000 `@N`. 503 `index_pending` si el índice de rutas aún no está."}
}

// intParam lee un entero opcional de 1 a top; sin él vale def.
func intParam(w http.ResponseWriter, r *http.Request, name string, def, top int) (int, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > top {
		fail(w, http.StatusBadRequest, "invalid_request", name+" va de 1 a "+strconv.Itoa(top)+".")
		return 0, false
	}
	return n, true
}

func (a *API) mostChanged(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rel, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	days, good := intParam(w, r, "days", 30, autoria.MaxHotDays)
	if !good {
		return
	}
	limit, good := intParam(w, r, "limit", 20, autoria.MaxHotFiles)
	if !good {
		return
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
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	found, err := autoria.HotFiles(r.Context(), a.t.SearchDB, p.ID, rel, since, tip, limit+1)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: lo que más cambia", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la historia.")
		return
	}
	out := hotFilesJSON{Tx: tip, Days: days, Path: rel, Files: []hotFileJSON{}, Truncated: len(found) > limit}
	found = found[:min(len(found), limit)]
	for _, f := range found {
		out.Files = append(out.Files, hotFileJSON{Path: f.Path, Changes: f.Changes, Agents: f.Agents, Reverts: f.Reverts, LastTx: f.LastTx})
	}
	ok(w, out)
}

package api

// La evolución de una búsqueda guardada de quien llama (internal/searchwatch/evolucion.go): los recuentos por proyecto a lo largo
// de sus @N, la meta y la muestra hacia atrás. La misma puerta que las búsquedas guardadas: de la persona, con `user.community`.
//
//	GET  /api/v1/user/saved-searches/{id}/evolution   los recuentos (`?format=csv`)
//	PUT  /api/v1/user/saved-searches/{id}/goal        pone o quita la meta
//	POST /api/v1/user/saved-searches/{id}/sample      pide contar cambios anteriores

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/searchwatch"
)

const (
	evolutionRoute = "GET /api/v1/user/saved-searches/{id}/evolution"
	goalRoute      = "PUT /api/v1/user/saved-searches/{id}/goal"
	sampleRoute    = "POST /api/v1/user/saved-searches/{id}/sample"
)

func init() {
	docs[evolutionRoute] = opDoc{Tag: tCommunity, Summary: "Evolución de una búsqueda guardada", Perm: authz.UserCommunity, Resp: searchEvolutionJSON{},
		Query: []Param{{Name: "format", In: "query", Type: "string", Enum: []string{"csv"}, Desc: "csv: una fila por proyecto y cambio."}},
		Desc:  "Cuántas líneas y archivos coinciden en cada proyecto que puedes leer: el primer recuento y cada cambio, con su `@N`. Los anota el mismo pase que avisa. De un proyecto que ya no lees no salen ni cifras. Solo personas."}
	docs[goalRoute] = opDoc{Tag: tCommunity, Summary: "Poner o quitar la meta de una búsqueda guardada", Perm: authz.UserCommunity, Body: searchGoalIn{}, NoContent: true,
		Desc: "`goal` es a cuántas líneas quieres llegar (0, para eliminar algo); `null` la quita. Con meta, te llega un aviso cuando las coincidencias de un proyecto suben. Solo personas."}
	docs[sampleRoute] = opDoc{Tag: tCommunity, Summary: "Contar cambios anteriores de una búsqueda guardada", Perm: authz.UserCommunity, Body: searchSampleIn{}, Resp: searchSampleJSON{}, Status: 202,
		Desc: "Hasta 8 cambios repartidos entre `since` (sin él, 200 antes del último mirado) y el último, de una búsqueda ceñida a un proyecto. Se cuentan en segundo plano en unos minutos; con otra muestra pendiente, 409. Solo personas."}
}

type evolutionPointJSON struct {
	Tx      uint64    `json:"tx"`
	At      time.Time `json:"at"` // cuándo se anotó
	Lines   int       `json:"lines"`
	Files   int       `json:"files"`
	Partial bool      `json:"partial,omitempty"` // al menos tantas
}

type evolutionProjectJSON struct {
	Project string               `json:"project"`
	SeenTx  uint64               `json:"seen_tx"` // el último @N mirado
	Lines   int                  `json:"lines"`
	Files   int                  `json:"files"`
	Points  []evolutionPointJSON `json:"points"`
}

type searchEvolutionJSON struct {
	ID       string                 `json:"id"`
	Query    string                 `json:"query"`
	Goal     *int                   `json:"goal"`
	Met      bool                   `json:"met"`
	Lines    int                    `json:"lines"`
	Files    int                    `json:"files"`
	Partial  bool                   `json:"partial,omitempty"`
	Summary  string                 `json:"summary"`
	Sampling int                    `json:"sampling,omitempty"` // cambios anteriores que faltan por contar
	Projects []evolutionProjectJSON `json:"projects"`
}

type searchGoalIn struct {
	Goal *int `json:"goal"`
}

type searchSampleIn struct {
	Since uint64 `json:"since,omitempty"`
}

type searchSampleJSON struct {
	Points int `json:"points"`
}

var (
	goalField  = campoerr.Dato{Field: "goal", Expected: "un número de líneas entre 0 y 1000000, o null"}
	sinceField = campoerr.Dato{Field: "since", Expected: "un @N anterior al último mirado"}
)

func searchEvolutionView(e searchwatch.Evolution) searchEvolutionJSON {
	lines, files, partial := e.Now()
	out := searchEvolutionJSON{ID: e.Search.ID.String(), Query: e.Search.Title(), Goal: e.Goal, Met: e.Met(), Lines: lines, Files: files,
		Partial: partial, Summary: e.Summary(), Sampling: e.Sampling, Projects: make([]evolutionProjectJSON, 0, len(e.Series))}
	for _, s := range e.Series {
		last := s.Last()
		p := evolutionProjectJSON{Project: s.Project, SeenTx: max(s.SeenTx, last.Tx), Lines: last.Lines, Files: last.Files,
			Points: make([]evolutionPointJSON, 0, len(s.Points))}
		for _, c := range s.Points {
			p.Points = append(p.Points, evolutionPointJSON{Tx: c.Tx, At: c.At, Lines: c.Lines, Files: c.Files, Partial: c.Partial})
		}
		out.Projects = append(out.Projects, p)
	}
	return out
}

// savedSearchOf es la puerta y el id de las rutas de una búsqueda.
func (a *API) savedSearchOf(w http.ResponseWriter, r *http.Request, c caller) (uuid.UUID, bool) {
	if !a.savedSearchGate(w, r, c) {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.savedSearchFail(w, r, searchwatch.ErrNotFound)
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) savedSearchEvolution(w http.ResponseWriter, r *http.Request, c caller) {
	id, found := a.savedSearchOf(w, r, c)
	if !found {
		return
	}
	format := r.URL.Query().Get("format")
	if format != "" && format != "csv" {
		failField(w, http.StatusBadRequest, "invalid_request", "format solo admite csv.",
			campoerr.Con(errors.New("format"), campoerr.Dato{Field: "format", Expected: "csv, o nada para JSON"}))
		return
	}
	e, err := a.searchWatches().For(c.actor.Token).Evolution(r.Context(), c.actor, c.actor.ID, id)
	if err != nil {
		a.savedSearchFail(w, r, err)
		return
	}
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="busqueda-`+id.String()+`.csv"`)
		w.Header().Set("Cache-Control", "no-store")
		if err := e.CSV(w); err != nil {
			slog.WarnContext(r.Context(), "api: evolución en CSV", "error", err)
		}
		return
	}
	ok(w, searchEvolutionView(e))
}

func (a *API) savedSearchGoal(w http.ResponseWriter, r *http.Request, c caller) {
	id, found := a.savedSearchOf(w, r, c)
	if !found {
		return
	}
	var in searchGoalIn
	if !readStrict(w, r, &in) {
		return
	}
	if err := a.searchWatches().For(c.actor.Token).SetGoal(r.Context(), c.actor.ID, id, in.Goal); err != nil {
		a.savedSearchFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) savedSearchSample(w http.ResponseWriter, r *http.Request, c caller) {
	id, found := a.savedSearchOf(w, r, c)
	if !found {
		return
	}
	var in searchSampleIn
	if !readStrict(w, r, &in) {
		return
	}
	n, err := a.searchWatches().For(c.actor.Token).Sample(r.Context(), c.actor, c.actor.ID, id, in.Since)
	if err != nil {
		a.savedSearchFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(searchSampleJSON{Points: n})
}

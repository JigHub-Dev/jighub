package api

// GET …/rules/simulate: de los últimos cambios de principal, cuáles habría retenido una zona protegida con estos patrones
// (internal/autoria/simular.go). No cambia nada: la zona se pone en `jig.toml`.

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/autoria"
)

type heldSimulatedJSON struct {
	Tx       uint64    `json:"tx"`
	Agent    string    `json:"agent"`
	Person   string    `json:"person,omitempty"`
	LandedAt time.Time `json:"landed_at"`
	Files    []string  `json:"files"` // hasta 5 de los que caen en la zona
	Total    int       `json:"total"`
}

type zoneSimulationJSON struct {
	Paths   []string            `json:"paths"`
	Tx      uint64              `json:"tx"`
	Looked  int                 `json:"looked"`
	Matched int                 `json:"matched"`
	Agents  map[string]int      `json:"agents"`
	Changes []heldSimulatedJSON `json:"changes"` // los retenidos más nuevos, hasta 100
}

func init() {
	docs["GET "+projectGroup+"/rules/simulate"] = opDoc{Tag: tTronco, Summary: "Probar una zona protegida contra los últimos cambios", Public: true, Perm: authz.ProjectRead, Resp: zoneSimulationJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Required: true, Desc: "Un patrón de `jig.toml` (`migrations/**`, `**/*.sql`); se repite, hasta 20."},
			{Name: "last", In: "query", Type: "integer", Desc: "Cuántos cambios de principal mirar, los más nuevos: 100 si no se dice, hasta 500."}},
		Desc: "Cuáles habrían esperado a que una persona los aprobara. No cambia nada ni cuenta las zonas que ya hay. 503 `index_pending` si el índice de rutas aún no está."}
}

func (a *API) zoneSimulate(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	patterns := r.URL.Query()["path"]
	zone, err := autoria.CompileZone(patterns)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", "path: "+err.Error()+".")
		return
	}
	last := 100
	if v := r.URL.Query().Get("last"); v != "" {
		if last, err = strconv.Atoi(v); err != nil || last < 1 || last > autoria.MaxSimulated {
			fail(w, http.StatusBadRequest, "invalid_request", "last va de 1 a "+strconv.Itoa(autoria.MaxSimulated)+".")
			return
		}
	}
	if a.t.SearchDB == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	tip, good := a.pathIndexReady(w, r.Context(), p)
	if !good {
		return
	}
	found, err := autoria.SimulateZone(r.Context(), a.t.SearchDB, p.ID, zone, int64(tip), last)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: probar una zona", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return
	}
	out := zoneSimulationJSON{Paths: patterns, Tx: tip, Looked: found.Looked, Matched: found.Matched, Agents: found.Agents, Changes: []heldSimulatedJSON{}}
	for _, x := range found.Held {
		out.Changes = append(out.Changes, heldSimulatedJSON{Tx: uint64(x.Tx), Agent: x.Agent, Person: x.Human, LandedAt: x.LandedAt.UTC(), Files: x.Files, Total: x.Total})
	}
	ok(w, out)
}

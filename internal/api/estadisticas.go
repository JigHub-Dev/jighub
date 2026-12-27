package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/estadisticas"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Las cifras de los cambios de un proyecto (docs/diseno/ESTADISTICAS.md). Lee lo que jighub ya guarda, con topes y con un
// minuto de memoria; no llama a jig.

func (a *API) registerStats() {
	a.handle("GET "+projectGroup+"/stats", a.any(a.stats))
	a.registerReviewStats() // estadisticas_revision.go
}

type statsRowJSON struct {
	Name     string `json:"name"`
	Entered  int    `json:"entered"`
	Green    *int   `json:"green"`   // null sin corridas en verde anotadas
	Untested *int   `json:"pending"` // null sin corridas en verde anotadas
	Reverted int    `json:"reverted"`
	// MedianSecondsToGreen es null si no se sabe cuánto tardó ninguno.
	MedianSecondsToGreen *int64 `json:"median_seconds_to_green"`
	Clashes              *int   `json:"clashes"` // solo para miembros
}

type statsJSON struct {
	Trunk     string         `json:"trunk"`
	Days      int            `json:"days"`
	Since     time.Time      `json:"since"`
	Truncated bool           `json:"truncated"`
	Totals    statsRowJSON   `json:"totals"`
	Agents    []statsRowJSON `json:"agents"`
	People    []statsRowJSON `json:"people"` // vacío para quien no es miembro
	Folders   []statsRowJSON `json:"folders"`
}

func statsRow(f estadisticas.Fila, runs, clashes bool) statsRowJSON {
	j := statsRowJSON{Name: f.Nombre, Entered: f.Entraron, Reverted: f.Revertidos}
	if runs {
		j.Green, j.Untested = &f.EnVerde, &f.SinProbar
	}
	if f.Medidos > 0 {
		s := int64(f.Mediana / time.Second)
		j.MedianSecondsToGreen = &s
	}
	if clashes {
		j.Clashes = &f.Choques
	}
	return j
}

func statsRows(t estadisticas.Tabla, runs, clashes bool) []statsRowJSON {
	out := make([]statsRowJSON, len(t.Filas))
	for i, f := range t.Filas {
		out[i] = statsRow(f, runs, clashes)
	}
	return out
}

func (a *API) stats(w http.ResponseWriter, r *http.Request, c caller) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	p, err := a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	if sinLeer(w, r, err) {
		return
	}
	if err != nil || !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	days = estadisticas.Rango(days)
	format := r.URL.Query().Get("format")
	if !knownChoice(w, http.StatusBadRequest, "bad_request", "format", format, []string{"csv"}) {
		return
	}
	var otro *estadisticas.Tronco
	trunk := strings.TrimSpace(r.URL.Query().Get("trunk"))
	if trunk != "" && trunk != jigd.Principal {
		if a.t.JD == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Los troncos no están disponibles.")
			return
		}
		ts, err := a.t.JD.Trunks(jigd.WithTrunk(r.Context(), ""), p.JigdProject)
		if err != nil {
			a.failJD(w, err)
			return
		}
		t, found := ts.Find(trunk)
		if !found {
			fail(w, http.StatusNotFound, "not_found", "No existe ese tronco.")
			return
		}
		otro = estadisticas.OtroTronco(a.t.JD, p.JigdProject, t)
	}
	now := time.Now()
	s, err := a.figures.Cargar(r.Context(), a.d.Q, p.ID, days, a.member(r.Context(), c, p), now, otro)
	if err != nil {
		slog.Error("api: estadísticas", "proyecto", p.ID, "tronco", trunk, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las estadísticas.")
		return
	}
	if format == "csv" {
		estadisticas.ServirCSV(w, org.Slug+"-"+p.Slug+s.Sufijo()+"-"+strconv.Itoa(days)+"d", s, now)
		return
	}
	total := statsRow(s.Total, s.HayCorridas, s.ConChoques())
	total.Name = ""
	if s.Tronco == "" {
		trunk = jigd.Principal
	}
	ok(w, statsJSON{Trunk: trunk, Days: days, Since: s.Desde, Truncated: s.Recortado, Totals: total,
		Agents: statsRows(s.Agentes, s.HayCorridas, s.ConChoques()), People: statsRows(s.Personas, s.HayCorridas, false),
		Folders: statsRows(s.Ruta, s.HayCorridas, s.ConChoques())})
}

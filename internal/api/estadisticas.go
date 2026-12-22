package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/estadisticas"
	"jighub/internal/store"
)

// Las cifras de los cambios de un proyecto (docs/diseno/ESTADISTICAS.md). Lee lo que jighub ya guarda, con topes y con un
// minuto de memoria; no llama a jig.

func (a *API) registerStats() {
	a.handle("GET "+projectGroup+"/stats", a.any(a.stats))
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
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	p, err := a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	if err != nil || !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	days = estadisticas.Rango(days)
	s, err := a.figures.Cargar(r.Context(), a.d.Q, p.ID, days, a.member(r.Context(), c, p), time.Now())
	if err != nil {
		slog.Error("api: estadísticas", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las estadísticas.")
		return
	}
	total := statsRow(s.Total, s.HayCorridas, s.Miembro)
	total.Name = ""
	ok(w, statsJSON{Days: days, Since: s.Desde, Truncated: s.Recortado, Totals: total,
		Agents: statsRows(s.Agentes, s.HayCorridas, s.Miembro), People: statsRows(s.Personas, s.HayCorridas, false),
		Folders: statsRows(s.Ruta, s.HayCorridas, s.Miembro)})
}

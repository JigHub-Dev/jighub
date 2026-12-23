package web

// Las semanas de la lista de incidentes y la descarga del informe de uno (internal/incidentes), que es el mismo que el de
// la API.

import (
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"time"

	"jighub/internal/estadisticas"
	"jighub/internal/incidentes"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

const incidentWeeks = 8

// IncidentWeek es una fila de «Por semana».
type IncidentWeek struct {
	From              time.Time
	Opened, Recovered int
	Red, MeanRecovery string // "" si no hubo
}

// weeksOf son las últimas semanas, la actual primero. nil si en ninguna pasó nada.
func weeksOf(v jigd.VerifyFull, now time.Time) []IncidentWeek {
	days := (incidentWeeks-1)*7 + (int(now.UTC().Weekday())+6)%7 + 1
	m := estadisticas.MetricasDeIncidentes(v, now, days, estadisticas.AgrupaSemana)
	if m.Total.Abiertos == 0 && m.Total.Recuperados == 0 && m.Total.Roto == 0 {
		return nil
	}
	var out []IncidentWeek
	for _, x := range slices.Backward(m.Periodos) {
		week := IncidentWeek{From: x.Desde, Opened: x.Abiertos, Recovered: x.Recuperados}
		if x.Roto > 0 {
			week.Red = fmtDur(x.Roto.Milliseconds())
		}
		if x.Recuperados > 0 {
			week.MeanRecovery = fmtDur(x.Media.Milliseconds())
		}
		out = append(out, week)
	}
	return out
}

func (s *Server) incidentReport(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.notFound(w, r)
		return
	}
	p := ref.Project
	v, err := s.verifyFor(ctx, p)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	d, found, err := incidentes.Reunir(ctx, s.q, p, ref.Org.Slug+"/"+p.Slug, v, id, s.notesMember(ctx, p, u))
	if err != nil {
		slog.Error("informe del incidente", "proyecto", p.ID, "incidente", id, "error", err)
		http.Error(w, "No se pudo armar el informe.", http.StatusInternalServerError)
		return
	}
	if !found {
		s.notFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/markdown; charset=utf-8")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": incidentes.Archivo(p.Slug, id)}))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(d.Markdown(time.Now())))
}

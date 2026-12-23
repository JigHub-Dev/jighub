package api

// GET …/pulse: el resumen de un periodo de un proyecto (community.PeriodSummary).

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/community"
)

func (a *API) registerPeriod() {
	a.handle("GET "+projectGroup+"/pulse", a.any(a.periodSummary))
}

func (a *API) periodSummary(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	q := r.URL.Query()
	asCSV, good := pulseAsCSV(w, q.Get("format"))
	if !good {
		return
	}
	from, to, err := community.PeriodWindow(q.Get("days"), q.Get("since"), q.Get("until"), time.Now())
	if errors.Is(err, community.ErrPeriod) {
		fail(w, http.StatusBadRequest, "invalid_request", "days va de 1 a 366; o since y until son fechas AAAA-MM-DD con como mucho 366 días entre ellas.")
		return
	}
	out, err := com.PeriodSummary(r.Context(), c.actor, p, from, to)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: resumen del periodo", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo armar el resumen.")
		return
	}
	if asCSV {
		writeResponseCSV(w, r, org.Slug+"-"+p.Slug, out.Responses)
		return
	}
	ok(w, out)
}

// pulseAsCSV lee format: json (o nada) da el resumen entero; csv, las cifras de respuesta.
func pulseAsCSV(w http.ResponseWriter, format string) (csv, good bool) {
	switch format {
	case "", "json":
		return false, true
	case "csv":
		return true, true
	}
	failChoice(w, http.StatusBadRequest, "invalid_request", "format", []string{"json", "csv"})
	return false, false
}

func writeResponseCSV(w http.ResponseWriter, r *http.Request, name string, h community.ResponseHealth) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="respuesta-`+name+`.csv"`)
	if err := community.WriteResponseCSV(w, h); err != nil {
		slog.WarnContext(r.Context(), "api: cifras de respuesta en CSV", "error", err)
	}
}

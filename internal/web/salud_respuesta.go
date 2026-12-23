package web

// Respuesta a la comunidad en el resumen de un periodo (community/salud_respuesta.go): la tabla y las descargas.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/community"
)

// responseRow es una cifra de este periodo y la del anterior.
type responseRow struct {
	Label, Current, Previous string
}

func responseRows(h community.ResponseHealth) []responseRow {
	n := strconv.Itoa
	by := func(b community.ResponseBy) string {
		if b.Count == 0 {
			return "0"
		}
		return n(b.Count) + " (mediana " + community.WaitText(b.MedianSeconds) + ")"
	}
	kind := func(c *community.ResponseCounts) string {
		if c == nil {
			return "apagado"
		}
		return n(c.Opened) + " abiertos, " + n(c.Unanswered) + " sin responder, mediana " + community.WaitText(c.First.MedianSeconds)
	}
	back := func(all, returned int) string { return n(all) + " (volvieron " + n(returned) + ")" }
	row := func(label string, get func(community.ResponsePeriod) string) responseRow {
		return responseRow{Label: label, Current: get(h.Current), Previous: get(h.Previous)}
	}
	return []responseRow{
		row("Abiertos", func(p community.ResponsePeriod) string { return n(p.Total.Opened) }),
		row("Sin responder", func(p community.ResponsePeriod) string { return n(p.Total.Unanswered) }),
		row("Mediana hasta la primera respuesta", func(p community.ResponsePeriod) string { return community.WaitText(p.Total.First.MedianSeconds) }),
		row("Respondió primero una persona", func(p community.ResponsePeriod) string { return by(p.Total.ByPerson) }),
		row("Respondió primero un agente", func(p community.ResponsePeriod) string { return by(p.Total.ByAgent) }),
		row("Solo han respondido agentes", func(p community.ResponsePeriod) string { return n(p.Total.AgentsOnly) }),
		row("Issues", func(p community.ResponsePeriod) string { return kind(p.Issues) }),
		row("Discusiones", func(p community.ResponsePeriod) string { return kind(p.Discussions) }),
		row("Propuestas", func(p community.ResponsePeriod) string { return kind(p.Proposals) }),
		row("Preguntas resueltas", func(p community.ResponsePeriod) string {
			return n(p.Questions.Resolved) + " de " + n(p.Questions.Asked)
		}),
		row("Respuestas aceptadas de una persona", func(p community.ResponsePeriod) string { return n(p.Questions.ByPerson) }),
		row("Respuestas aceptadas de un agente", func(p community.ResponsePeriod) string { return n(p.Questions.ByAgent) }),
		row("Personas nuevas", func(p community.ResponsePeriod) string { return back(p.Newcomers.People, p.Newcomers.PeopleReturned) }),
		row("Agentes nuevos", func(p community.ResponsePeriod) string { return back(p.Newcomers.Agents, p.Newcomers.AgentsReturned) }),
	}
}

// responseHref es la dirección de la descarga con el mismo periodo que se está mirando.
func responseHref(path string, days int, since, until, format string) string {
	q := url.Values{"formato": {format}}
	if days > 0 {
		q.Set("dias", strconv.Itoa(days))
	}
	if since != "" {
		q.Set("desde", since)
	}
	if until != "" {
		q.Set("hasta", until)
	}
	return path + "?" + q.Encode()
}

// serveResponseDownload contesta las cifras como archivo si format es csv o json. scope es «org» u «org/proyecto».
func serveResponseDownload(w http.ResponseWriter, r *http.Request, format, scope string, h community.ResponseHealth) bool {
	name := "respuesta-" + strings.ReplaceAll(scope, "/", "-")
	var err error
	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		err = community.WriteResponseCSV(w, h)
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
		err = json.NewEncoder(w).Encode(struct {
			Scope string `json:"scope"`
			community.ResponseHealth
		}{scope, h})
	default:
		return false
	}
	if err != nil {
		slog.WarnContext(r.Context(), "descarga de las cifras de respuesta", "error", err)
	}
	return true
}

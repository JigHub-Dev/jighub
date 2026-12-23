package api

// Las cifras de los incidentes por periodo y el informe de uno en Markdown (internal/incidentes). Leen lo mismo que
// /incidents y piden lo mismo: project.read, y ser miembro para las notas.

import (
	"mime"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/estadisticas"
	"jighub/internal/incidentes"
)

type incidentPeriodJSON struct {
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Opened    int       `json:"opened"`
	Recovered int       `json:"recovered"`
	Dismissed int       `json:"dismissed"`
	// Los tiempos van en segundos. La media y el máximo son de los recuperados en el periodo.
	RedSeconds          int64 `json:"red_seconds"`
	MeanRecoverySeconds int64 `json:"mean_recovery_seconds"`
	MaxRecoverySeconds  int64 `json:"max_recovery_seconds"`
}

type incidentMetricsJSON struct {
	Enabled bool                 `json:"enabled"`
	Days    int                  `json:"days"`
	By      string               `json:"by"`
	Total   incidentPeriodJSON   `json:"total"`
	Periods []incidentPeriodJSON `json:"periods"`
	OpenNow int                  `json:"open_now"`
	// Reverted son los abiertos en el rango que acabaron en una reversión.
	Reverted         int `json:"reverted"`
	WithoutCloseTime int `json:"without_close_time"`
	// Hidden son los incidentes que jig cuenta y ya no guarda: con alguno, lo anterior a complete_since puede estar incompleto.
	Hidden        int        `json:"hidden"`
	CompleteSince *time.Time `json:"complete_since,omitempty"`
}

func incidentPeriod(p estadisticas.Periodo) incidentPeriodJSON {
	return incidentPeriodJSON{From: p.Desde, To: p.Hasta, Opened: p.Abiertos, Recovered: p.Recuperados, Dismissed: p.Descartados,
		RedSeconds: int64(p.Roto / time.Second), MeanRecoverySeconds: int64(p.Media / time.Second), MaxRecoverySeconds: int64(p.Maximo / time.Second)}
}

func (a *API) incidentMetrics(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	q := r.URL.Query()
	days := estadisticas.DiasDeIncidentes
	if s := q.Get("days"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > estadisticas.MaxDiasDeIncidentes {
			failDetails(w, http.StatusBadRequest, "bad_request", "days va de 1 a "+strconv.Itoa(estadisticas.MaxDiasDeIncidentes)+".",
				campoerr.Dato{Field: "days", Min: 1, Max: estadisticas.MaxDiasDeIncidentes})
			return
		}
		days = n
	}
	by := q.Get("by")
	switch by {
	case "":
		by = estadisticas.AgrupaSemana
	case estadisticas.AgrupaDia, estadisticas.AgrupaSemana, estadisticas.AgrupaMes:
	default:
		failDetails(w, http.StatusBadRequest, "bad_request", "by es day, week o month.",
			campoerr.Dato{Field: "by", Allowed: []string{estadisticas.AgrupaDia, estadisticas.AgrupaSemana, estadisticas.AgrupaMes}})
		return
	}
	v, err := a.t.JD.VerifyFull(readTrunk(r).Context(), p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	m := estadisticas.MetricasDeIncidentes(v, time.Now(), days, by)
	out := incidentMetricsJSON{Enabled: v.Enabled, Days: days, By: by, Total: incidentPeriod(m.Total), Periods: []incidentPeriodJSON{},
		OpenNow: m.AbiertosAhora, Reverted: m.Revertidos, WithoutCloseTime: m.SinCierre, Hidden: m.Ocultos}
	for _, x := range m.Periodos {
		out.Periods = append(out.Periods, incidentPeriod(x))
	}
	if !m.CompletoDesde.IsZero() {
		out.CompleteSince = &m.CompletoDesde
	}
	ok(w, out)
}

func (a *API) incidentReport(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	id, good := incidentParam(w, r)
	if !good {
		return
	}
	ctx := readTrunk(r).Context()
	v, err := a.t.JD.VerifyFull(ctx, p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	d, found, err := incidentes.Reunir(ctx, a.d.Q, p, org.Slug+"/"+p.Slug, v, id, a.member(ctx, c, p))
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo armar el informe.")
		return
	}
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No existe ese incidente.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/markdown; charset=utf-8")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": incidentes.Archivo(p.Slug, id)}))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(d.Markdown(time.Now())))
}

func init() {
	b := projectGroup + "/incidents"
	docs["GET "+b+"/metrics"] = opDoc{Tag: tVivo, Summary: "Cifras de los incidentes por periodo", Public: true, Perm: authz.ProjectRead, Resp: incidentMetricsJSON{},
		Query: []Param{pReadTrunk, {Name: "days", In: "query", Type: "integer", Desc: "Cuántos días, hoy incluido: de 1 a 365 (90 por defecto)."},
			{Name: "by", In: "query", Type: "string", Desc: "Cómo se reparten: `day`, `week` (por defecto, de lunes a lunes) o `month`. Las fechas son UTC."}},
		Desc: "Cuántos incidentes se abrieron y se recuperaron, el tiempo en rojo y lo que tardó en volver el verde, en el rango y en cada periodo. La recuperación cuenta los cerrados en el periodo, sin los descartados. jig guarda solo los últimos incidentes: `hidden` dice cuántos faltan."}
	docs["GET "+b+"/{id}/report"] = opDoc{Tag: tVivo, Summary: "Informe de un incidente en Markdown", Public: true, Perm: authz.ProjectRead, Download: "text/markdown", Query: []Param{pReadTrunk},
		Desc: "Resumen, línea de tiempo, pruebas que fallan, salida del verificador y, para miembros, las notas de postmortem. Lo que escribió otra persona o la salida de las pruebas va entre marcas y en bloques de código."}
}

package api

// Lo de «Estadísticas» que no sale de lo guardado por jighub: cuánto tiempo estuvo verde el tronco y la reversión por agente y
// modelo que calcula jig. Los mismos cálculos y permisos que la pantalla; va aparte de `stats` porque pregunta a jig.

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/estadisticas"
	"jighub/internal/jigd"
)

type reliabilityGroupJSON struct {
	Name      string `json:"name"`
	Entered   int    `json:"entered"`
	Reverted  int    `json:"reverted"`
	Reapplied int    `json:"reapplied"`
	Incidents int    `json:"incidents"`
}

type reliabilityRevertsJSON struct {
	Entered   int                    `json:"entered"`
	Reverted  int                    `json:"reverted"`
	Reapplied int                    `json:"reapplied"`
	Agents    []reliabilityGroupJSON `json:"agents"`
	Models    []reliabilityGroupJSON `json:"models"`
}

type reliabilityJSON struct {
	Days  int       `json:"days"`
	Since time.Time `json:"since"`
	// Enabled: el verificador está encendido. Sin él no hay verde que medir.
	Enabled bool `json:"verification_enabled"`
	// GreenPercent y BrokenSeconds son null sin tronco o si ningún cambio ha pasado las pruebas.
	GreenPercent  *float64 `json:"green_percent"`
	BrokenSeconds *int64   `json:"broken_seconds"`
	Red           bool     `json:"red"`
	// Reverts es null si jig no respondió.
	Reverts *reliabilityRevertsJSON `json:"reverts"`
}

func (a *API) registerReliability() {
	a.handle("GET "+projectGroup+"/stats/reliability", a.any(a.reliability))
}

func init() {
	docs["GET "+projectGroup+"/stats/reliability"] = opDoc{Tag: tVivo, Summary: "Verde y reversiones", Public: true, Perm: authz.ProjectRead, Resp: reliabilityJSON{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "7, 30 (por defecto) o 90, contando hoy (días UTC)."}},
		Desc:  "Qué parte del rango estuvo el tronco en verde y cuánto tiempo roto, y los cambios entrados, revertidos y reaplicados en total, por agente y por modelo. `reverts` es `null` si jig no respondió."}
}

func (a *API) reliability(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	days = estadisticas.Rango(days)
	v, err := a.t.JD.VerifyFull(ctx, p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	v.Incident = jigd.ParseIncident(v.IncidentRaw)
	now := time.Now()
	since := estadisticas.Desde(now, days)
	out := reliabilityJSON{Days: days, Since: since, Enabled: v.Enabled, Red: v.Incident != nil}
	if v.Enabled {
		var first time.Time
		if f, err := a.d.Q.StatsFirstTrunk(ctx, p.ID); err == nil && f.Valid {
			first = f.Time
		}
		g := estadisticas.TiempoEnVerde(since, now, first, estadisticas.IntervalosDeVerify(v))
		// Sin incidentes no es lo mismo que en verde: hace falta alguna corrida que haya pasado.
		if g.Hay && (v.Green != nil || v.GreenFull != nil) {
			broken := int64(g.Roto / time.Second)
			out.GreenPercent, out.BrokenSeconds = &g.Pct, &broken
		}
	}
	if st, err := a.t.JD.Stats(ctx, p.JigdProject, strconv.Itoa(days)+"d"); err != nil {
		slog.Warn("api: stats de jig", "proyecto", p.JigdProject, "error", err)
	} else {
		group := func(dim string) []reliabilityGroupJSON {
			rows := []reliabilityGroupJSON{}
			for _, x := range st.Tables[dim].Groups {
				rows = append(rows, reliabilityGroupJSON{Name: x.Key, Entered: x.Entered, Reverted: x.Reverted, Reapplied: x.Reapplied, Incidents: x.Incidents})
			}
			return rows
		}
		out.Reverts = &reliabilityRevertsJSON{Entered: st.Totals.Entered, Reverted: st.Totals.Reverted, Reapplied: st.Totals.Reapplied,
			Agents: group("agent"), Models: group("model")}
	}
	ok(w, out)
}

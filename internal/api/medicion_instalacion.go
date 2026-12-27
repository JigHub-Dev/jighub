package api

// La medición de uso por organización y mes: GET /api/v1/instance/metering, lo mismo que «jighub admin medicion»
// (internal/informeuso/medicion.go). No cobra nada. Solo para la persona que administra la instalación.

import (
	"context"
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/informeuso"
)

type instanceMeteringOrgJSON struct {
	Slug           string `json:"organization"`
	Name           string `json:"name"`
	Plan           string `json:"plan"`
	Days           int    `json:"days_measured"`
	MembersPeak    int    `json:"members_peak"`
	AgentsPeak     int    `json:"agents_peak"`
	ProjectsPeak   int    `json:"projects_peak"`
	StoragePeak    int64  `json:"storage_bytes_peak"`
	StorageAverage int64  `json:"storage_bytes_average"`
	Runs           int    `json:"task_runs"`
}

type instanceMeteringJSON struct {
	Month         string                    `json:"month"`
	Generated     time.Time                 `json:"generated_at"`
	Complete      bool                      `json:"complete"`
	Organizations []instanceMeteringOrgJSON `json:"organizations"`
}

func meteringJSON(m informeuso.Medicion) instanceMeteringJSON {
	out := instanceMeteringJSON{Month: m.Month, Generated: m.Generated, Complete: m.Complete, Organizations: []instanceMeteringOrgJSON{}}
	for _, u := range m.Organizations {
		out.Organizations = append(out.Organizations, instanceMeteringOrgJSON(u))
	}
	return out
}

func init() {
	docs["GET /api/v1/instance/metering"] = opDoc{Tag: tCuenta, Summary: "Medición de uso por organización y mes", Perm: authz.InstanceManage, Resp: instanceMeteringJSON{},
		Query: []Param{{Name: "month", In: "query", Type: "string", Desc: "AAAA-MM en UTC; sin él, el mes en curso."},
			{Name: "format", In: "query", Type: "string", Enum: []string{"json", "csv"}, Desc: "`json` (por omisión) o `csv`: un archivo con una fila por organización."}},
		Desc: "`month`: AAAA-MM en UTC; sin él, el mes en curso. Con `format=csv` sale un archivo con una fila por organización. De cada una: plan, días con foto, máximos de miembros, agentes, proyectos y espacio, espacio medio y ejecuciones de tareas. `complete` dice si el mes ya terminó. No cobra nada. Solo la persona que administra la instalación; pedirlo queda en la auditoría."}
}

func (a *API) registerInstanceMetering() {
	a.handle("GET /api/v1/instance/metering", a.need(a.instanceMetering))
}

// SetInstanceMetering conecta quien resume un mes; sin él la ruta contesta 503.
func (a *API) SetInstanceMetering(f func(context.Context, time.Time) (informeuso.Medicion, error)) {
	a.metering = f
}

func (a *API) instanceMetering(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "metering")
		return
	}
	if a.metering == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no mide su uso.")
		return
	}
	asCSV, good := csvWanted(w, r)
	if !good {
		return
	}
	month, err := informeuso.ParseMes(r.URL.Query().Get("month"), time.Now())
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", "`month` se escribe AAAA-MM y no puede ser posterior al actual.")
		return
	}
	out, err := a.metering(r.Context(), month)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer la medición.")
		return
	}
	a.au.Log(r.Context(), audit.Event{Action: audit.UsageReportRead, ResourceKind: "instance", ResourceID: "medicion", IP: c.ip,
		Detail: map[string]any{"origen": "api", "mes": out.Month}}.By(c.actor))
	w.Header().Set("Cache-Control", "no-store")
	if asCSV {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="medicion-`+out.Month+`.csv"`)
		_ = out.WriteCSV(w)
		return
	}
	ok(w, meteringJSON(out))
}

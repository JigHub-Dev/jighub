package terminal

// La medición de uso por organización y mes: /api/v1/instance/metering. Solo para la persona que administra la instalación.

import (
	"io"
	"net/http"
	"net/url"
)

var ordenMedicionInstalacion = orden{ruta: "instalacion medicion", opts: "[--mes AAAA-MM] [--csv si]",
	valores: []string{"mes", "csv"}, hacer: (*peticion).instalacionMedicion,
	ayuda: "Uso de cada organización en un mes (UTC), para facturar: plan, máximos de miembros, agentes, proyectos y espacio, y\nejecuciones de tareas. Sin --mes, el mes en curso. Con --csv si saca el archivo: jh instalacion medicion --mes 2027-01\n--csv si > enero.csv. No cobra nada. Solo para quien administra la instalación, con un token sin recortar."}

type medicionDelMes struct {
	Month         string `json:"month"`
	Complete      bool   `json:"complete"`
	Organizations []struct {
		Slug     string `json:"organization"`
		Plan     string `json:"plan"`
		Days     int    `json:"days_measured"`
		Members  int    `json:"members_peak"`
		Agents   int    `json:"agents_peak"`
		Projects int    `json:"projects_peak"`
		Storage  int64  `json:"storage_bytes_peak"`
		Average  int64  `json:"storage_bytes_average"`
		Runs     int    `json:"task_runs"`
	} `json:"organizations"`
}

func (p *peticion) instalacionMedicion() error {
	q := url.Values{}
	if v := p.valores["mes"]; v != "" {
		q.Set("month", v)
	}
	if v, set := p.valores["csv"]; set {
		if v != "si" {
			return uso("--csv es si.")
		}
		q.Set("format", "csv")
		data, err := p.api(http.MethodGet, "/api/v1/instance/metering", q, nil)
		if err != nil {
			return err
		}
		_, err = io.WriteString(p.out, limpiar(string(data)))
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/instance/metering", q, nil, func(x medicionDelMes) {
		state := "en curso"
		if x.Complete {
			state = "terminado"
		}
		p.di("Mes %s (%s)", linea(x.Month), state)
		for _, o := range x.Organizations {
			p.di("%s plan=%s dias=%d miembros=%d agentes=%d proyectos=%d bytes_max=%d bytes_medio=%d ejecuciones=%d",
				linea(o.Slug), linea(o.Plan), o.Days, o.Members, o.Agents, o.Projects, o.Storage, o.Average, o.Runs)
		}
	})
}

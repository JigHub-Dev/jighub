package terminal

// El informe de uso de la instalación: /api/v1/instance/usage. Solo para la persona que la administra.

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
)

var ordenUsoInstalacion = orden{ruta: "instalacion uso", opts: "[--dias N] [--csv organizaciones|cuentas]",
	valores: []string{"dias", "csv"}, hacer: (*peticion).instalacionUso,
	ayuda: "Cuántas personas usan la instalación y cuántas llevan --dias (90) sin actividad, y los miembros, proyectos y espacio de\ncada organización. Con --csv saca una de las dos tablas: jh instalacion uso --csv cuentas > cuentas.csv. Solo para quien\nadministra la instalación, con un token sin recortar."}

type usoDeLaInstalacion struct {
	InactiveDays int `json:"inactive_days"`
	People       struct {
		Total    int `json:"total"`
		Active   int `json:"active"`
		Inactive int `json:"inactive"`
		Disabled int `json:"disabled"`
	} `json:"people"`
	Organizations []struct {
		Slug     string `json:"slug"`
		Members  int64  `json:"members"`
		Projects int64  `json:"projects"`
		Total    int64  `json:"total_bytes"`
	} `json:"organizations"`
}

func (p *peticion) instalacionUso() error {
	q := url.Values{}
	if v, set := p.valores["dias"]; set {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return uso("--dias es un número de días mayor que cero.")
		}
		q.Set("inactive_days", strconv.Itoa(n))
	}
	if v, set := p.valores["csv"]; set {
		section, known := map[string]string{"organizaciones": "organizations", "cuentas": "accounts"}[v]
		if !known {
			return uso("--csv es organizaciones o cuentas.")
		}
		q.Set("format", "csv")
		q.Set("section", section)
		data, err := p.api(http.MethodGet, "/api/v1/instance/usage", q, nil)
		if err != nil {
			return err
		}
		_, err = io.WriteString(p.out, limpiar(string(data)))
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/instance/usage", q, nil, func(x usoDeLaInstalacion) {
		p.di("Personas: %d (activas %d, sin actividad en %d días %d, desactivadas %d)", x.People.Total, x.People.Active, x.InactiveDays, x.People.Inactive, x.People.Disabled)
		for _, o := range x.Organizations {
			p.di("%s miembros=%d proyectos=%d bytes=%d", linea(o.Slug), o.Members, o.Projects, o.Total)
		}
	})
}

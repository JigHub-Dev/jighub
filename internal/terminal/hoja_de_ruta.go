package terminal

// ---- hoja de ruta ----

import (
	"net/url"
	"strings"
)

func ordenesHojaDeRuta() []orden {
	return []orden{
		{ruta: "hoja-de-ruta", args: "<organización|org/proyecto>", n: 1, hacer: (*peticion).hojaDeRuta,
			ayuda: "Los hitos en el tiempo con su avance y lo que entró en cada versión, de un proyecto o de una organización."},
	}
}

type rutaHito struct {
	Project    string  `json:"project"`
	Title      string  `json:"title"`
	DueOn      *string `json:"due_on"`
	State      string  `json:"state"`
	Open       int     `json:"open_issues"`
	Closed     int     `json:"closed_issues"`
	Percent    int     `json:"percent"`
	Version    string  `json:"version"`
	ForecastOn *string `json:"forecast_on"`
	Late       bool    `json:"late"`
}

type versionRuta struct {
	Project   string   `json:"project"`
	Tag       string   `json:"tag"`
	Title     string   `json:"title"`
	Tx        uint64   `json:"tx"`
	Changes   int      `json:"changes"`
	Tasks     int      `json:"tasks"`
	TaskNames []string `json:"task_names"`
}

type rutaMes struct {
	Month      string        `json:"month"`
	Milestones []rutaHito    `json:"milestones"`
	Versions   []versionRuta `json:"versions"`
}

type hojaDeRuta struct {
	Overdue  []rutaHito `json:"overdue"`
	Upcoming []rutaMes  `json:"upcoming"`
	Undated  []rutaHito `json:"undated"`
	Pending  []struct {
		Project  string `json:"project"`
		SinceTag string `json:"since_tag"`
		SinceTx  uint64 `json:"since_tx"`
		Changes  int    `json:"changes"`
		Tasks    int    `json:"tasks"`
	} `json:"pending"`
	Delivered []rutaMes `json:"delivered"`
	Truncated bool      `json:"truncated"`
}

func (p *peticion) hojaDeRuta() error {
	varios := !strings.Contains(p.args[0], "/")
	var ruta string
	if varios {
		if p.args[0] == "" || p.args[0] == "." || p.args[0] == ".." {
			return uso("Escribe la organización o el proyecto como organización/proyecto.")
		}
		ruta = "/api/v1/orgs/" + url.PathEscape(p.args[0]) + "/roadmap"
	} else {
		base, err := p.proyecto(0)
		if err != nil {
			return err
		}
		ruta = base + "/roadmap"
	}
	return leer(p, ruta, nil, func(h hojaDeRuta) { p.pintaHojaDeRuta(h, varios) })
}

func (p *peticion) pintaHojaDeRuta(h hojaDeRuta, varios bool) {
	nombre := func(proyecto, que string) string {
		if varios {
			return linea(proyecto + " · " + que)
		}
		return linea(que)
	}
	hitos := func(l []rutaHito) {
		for _, m := range l {
			extra := ""
			if m.State == "closed" {
				extra += ", cerrado"
			}
			if m.DueOn != nil {
				extra += p.tr(", para el ") + linea(*m.DueOn)
			}
			if m.ForecastOn != nil {
				extra += p.tr(", al ritmo actual ") + linea(*m.ForecastOn)
				if m.Late {
					extra += p.tr(" (no llega)")
				}
			}
			if m.Version != "" {
				extra += p.tr(", publicado como ") + linea(m.Version)
			}
			p.di("  %s: %d %% (%d abiertas, %d cerradas%s)", nombre(m.Project, m.Title), m.Percent, m.Open, m.Closed, extra)
		}
	}
	if len(h.Overdue)+len(h.Upcoming)+len(h.Undated)+len(h.Pending)+len(h.Delivered) == 0 {
		p.di("No hay hitos ni versiones.")
		return
	}
	if len(h.Overdue) > 0 {
		p.di("Vencidos:")
		hitos(h.Overdue)
	}
	for _, m := range h.Upcoming {
		p.di("Para %s:", linea(m.Month))
		hitos(m.Milestones)
	}
	if len(h.Undated) > 0 {
		p.di("Sin fecha:")
		hitos(h.Undated)
	}
	for _, x := range h.Pending {
		p.di("En el tronco sin versión, desde %s (@%d): %d cambios, %d tareas", linea(x.SinceTag), x.SinceTx, x.Changes, x.Tasks)
	}
	for _, m := range h.Delivered {
		p.di("Entregado en %s:", linea(m.Month))
		for _, v := range m.Versions {
			p.di("  versión %s @%d: %d cambios, %d tareas. %s", nombre(v.Project, v.Tag), v.Tx, v.Changes, v.Tasks, linea(v.Title))
			if len(v.TaskNames) > 0 {
				p.di("    tareas: %s", linea(strings.Join(v.TaskNames, "; ")))
			}
		}
		hitos(m.Milestones)
	}
	if h.Truncated {
		p.di("Hay más de lo que cabe: se muestra lo más reciente.")
	}
}

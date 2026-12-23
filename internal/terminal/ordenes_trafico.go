package terminal

// Las visitas a las páginas de un proyecto y los nombres de jig de una organización que aún no son de ninguna cuenta.

import (
	"strconv"
	"strings"
	"time"
)

func ordenesTrafico() []orden {
	return []orden{
		{ruta: "trafico", args: argsProyecto, n: 1, hacer: (*peticion).trafico,
			ayuda: "Visitas a las páginas web del proyecto en los últimos 14 días: por día, páginas más vistas y de qué sitios llegan. No cuenta la API ni\njig. Pide los ajustes del proyecto."},
		{ruta: "organizacion nombres-sin-vincular", args: "<organización>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).nombresSinVincular,
			ayuda: "Nombres de jig con cambios que aún no son de ninguna cuenta. Solo para una persona que administra la organización; vincular es en la web."},
	}
}

func (p *peticion) trafico() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/traffic", nil, func(x struct {
		Views int64 `json:"views"`
		Days  []struct {
			Day      string `json:"day"`
			Views    int64  `json:"views"`
			Visitors int64  `json:"visitors"`
		} `json:"days"`
		Pages []struct {
			Path  string `json:"path"`
			Views int64  `json:"views"`
		} `json:"pages"`
		Referrers []struct {
			Domain string `json:"domain"`
			Views  int64  `json:"views"`
		} `json:"referrers"`
	}) {
		p.di("Visitas en 14 días: %d.", x.Views)
		for _, d := range x.Days {
			if d.Views > 0 {
				p.di("  %s: %s, %s", linea(d.Day), contados(d.Views, "visita", "visitas"), contados(d.Visitors, "persona aproximada", "personas aproximadas"))
			}
		}
		if len(x.Pages) > 0 {
			p.di("Páginas más vistas:")
			for _, y := range x.Pages {
				p.di("  %d  %s", y.Views, linea(y.Path))
			}
		}
		if len(x.Referrers) > 0 {
			p.di("Llegan desde:")
			for _, y := range x.Referrers {
				p.di("  %d  %s", y.Views, linea(y.Domain))
			}
		}
	})
}

func (p *peticion) nombresSinVincular() error {
	ruta, err := p.rutaOrg("/unlinked-names")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "Todos los nombres están vinculados.", func(x struct {
		Name     string    `json:"name"`
		Changes  int64     `json:"changes"`
		Projects []string  `json:"projects"`
		Last     time.Time `json:"last_change_at"`
	}) {
		p.di("%s  %s  %s  %s", linea(x.Name), contados(x.Changes, "cambio", "cambios"), linea(strings.Join(x.Projects, ",")), fecha(x.Last))
	})
}

// contados es «1 cambio» o «3 cambios».
func contados(n int64, uno, varios string) string {
	if n == 1 {
		return "1 " + uno
	}
	return strconv.FormatInt(n, 10) + " " + varios
}

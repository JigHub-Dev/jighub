package terminal

import "strings"

// Lo que se vigila en todos los proyectos. Se cambia proyecto a proyecto con «vigilar versiones».

func ordenesVigilancias() []orden {
	return []orden{
		{ruta: "vigilar lista", opts: optPagina, valores: paginadas, hacer: (*peticion).vigiliasMias,
			ayuda: "De qué proyectos te avisan de versiones nuevas o de marcadores que se mueven. Solo para personas."},
	}
}

func (p *peticion) vigiliasMias() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, "/api/v1/user/release-watches", q, "No vigilas versiones ni marcadores de ningún proyecto.", func(x struct {
		Project  string   `json:"project"`
		Releases bool     `json:"releases"`
		Markers  []string `json:"markers"`
	}) {
		var what []string
		if x.Releases {
			what = append(what, "versiones")
		}
		for _, m := range x.Markers {
			what = append(what, "@"+linea(m))
		}
		p.di("%s", partes(linea(x.Project), strings.Join(what, ", ")))
	})
}

package terminal

import "net/http"

// proyectoVisibilidad cambia quién puede ver un proyecto.
func (p *peticion) proyectoVisibilidad() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta+"/visibility", nil, map[string]any{"visibility": p.args[1]},
		func(r struct {
			Org          string `json:"org"`
			Slug         string `json:"slug"`
			Visibility   string `json:"visibility"`
			URL          string `json:"url"`
			ClosingInJig bool   `json:"closing_in_jig"`
			ClosedInJig  bool   `json:"closed_in_jig"`
		}) {
			p.di("%s/%s queda %s %s", linea(r.Org), linea(r.Slug), enClaroVisibilidad(r.Visibility), linea(r.URL))
			if r.ClosingInJig {
				p.di("En jig todavía se está cerrando; se reintenta solo.")
			}
			if r.ClosedInJig {
				p.di("En jig sigue cerrado: otra organización de esta instalación registró el mismo proyecto de jig y no lo tiene público.")
			}
		})
}

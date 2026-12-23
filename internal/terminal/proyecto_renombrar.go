package terminal

import "net/http"

// proyectoRenombrar cambia la dirección de un proyecto.
func (p *peticion) proyectoRenombrar() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta+"/slug", nil, map[string]any{"slug": p.args[1]},
		func(r struct {
			Org  string `json:"org"`
			Slug string `json:"slug"`
			URL  string `json:"url"`
		}) {
			p.di("El proyecto ahora está en %s/%s %s", linea(r.Org), linea(r.Slug), linea(r.URL))
		})
}

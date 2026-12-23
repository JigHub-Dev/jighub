package terminal

// Qué falta por configurar en la instalación: GET /api/v1/instance/setup.

import (
	"net/http"
	"strings"
)

var ordenPasosInstalacion = orden{ruta: "instalacion pasos", hacer: (*peticion).instalacionPasos,
	ayuda: "Qué falta por configurar en la instalación y dónde se arregla.\nSolo para quien administra la instalación, con un token sin recortar."}

func (p *peticion) instalacionPasos() error {
	type paso struct {
		Title     string   `json:"title"`
		Done      bool     `json:"done"`
		Body      string   `json:"body"`
		Variables []string `json:"variables"`
		Path      string   `json:"path"`
	}
	return hecho(p, http.MethodGet, "/api/v1/instance/setup", nil, nil, func(x struct {
		Done  int    `json:"done"`
		Steps []paso `json:"steps"`
	}) {
		p.di("Hechos %d de %d.", x.Done, len(x.Steps))
		for _, s := range x.Steps {
			if s.Done {
				p.di("hecho  %s", linea(s.Title))
				continue
			}
			p.di("FALTA  %s", linea(s.Title))
			p.di("       %s", linea(s.Body))
			if len(s.Variables) > 0 {
				p.di("       Variables: %s", linea(strings.Join(s.Variables, ", ")))
			}
			if s.Path != "" {
				p.di("       En la web: %s", linea(s.Path))
			}
		}
	})
}

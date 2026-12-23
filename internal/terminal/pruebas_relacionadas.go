package terminal

import (
	"net/url"
	"strings"
)

// pruebasDe es «pruebas-de»: qué archivos de pruebas van con unos archivos (separados por comas).
func (p *peticion) pruebasDe() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"path": strings.Split(p.args[1], ",")}
	if err := p.refCambio(q); err != nil {
		return err
	}
	return leer(p, base+"/related-tests", q, func(x struct {
		Tests []struct {
			Path string   `json:"path"`
			Why  string   `json:"why"`
			For  []string `json:"for"`
		} `json:"tests"`
		Untested  []string `json:"untested"`
		Truncated bool     `json:"truncated"`
		Partial   bool     `json:"partial"`
	}) {
		if len(x.Tests) == 0 && len(x.Untested) == 0 {
			p.di("No hay código por el que buscar pruebas en esas rutas.")
			return
		}
		for _, t := range x.Tests {
			p.di("%s (%s: %s)", linea(t.Path), linea(t.Why), linea(strings.Join(t.For, ", ")))
		}
		for _, f := range x.Untested {
			p.di("Sin pruebas halladas: %s", linea(f))
		}
		if x.Truncated {
			p.di("Hay más de las que van: pregunta por menos archivos a la vez.")
		}
		if x.Partial {
			p.di("No se miró qué importan todas las pruebas: puede faltar alguna de otra carpeta.")
		}
	})
}

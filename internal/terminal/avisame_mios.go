package terminal

import (
	"net/http"
	"net/url"
	"strconv"
)

// Lo que se sigue en el código en todos los proyectos. Es de personas.

func ordenesVigilarMios() []orden {
	return []orden{
		{ruta: "vigilar mios", opts: "[--quitar ID]", valores: []string{"quitar"}, hacer: (*peticion).vigilarMios,
			ayuda: "Las rutas, funciones y líneas que te avisan al cambiar, de todos tus proyectos; --quitar ID deja de seguir una. Solo para\npersonas."},
	}
}

func (p *peticion) vigilarMios() error {
	const ruta = "/api/v1/user/watches"
	if id := p.valores["quitar"]; id != "" {
		return hecho(p, http.MethodDelete, ruta+"/"+url.PathEscape(id), nil, nil, func(struct{}) { p.di("Ya no lo sigues.") })
	}
	return leer(p, ruta, nil, func(d struct {
		Watches []struct {
			ID       string `json:"id"`
			Kind     string `json:"kind"`
			Project  string `json:"project"`
			Path     string `json:"path"`
			Symbol   string `json:"symbol"`
			FromLine int    `json:"from_line"`
			ToLine   int    `json:"to_line"`
			Hidden   bool   `json:"hidden"`
		} `json:"watches"`
	}) {
		if len(d.Watches) == 0 {
			p.di("No sigues rutas, funciones ni líneas.")
		}
		for _, v := range d.Watches {
			if v.Hidden {
				p.di("%s", partes(v.ID, p.tr("en un proyecto que ya no puedes leer")))
				continue
			}
			que := ""
			switch v.Kind {
			case "funcion":
				que = linea(v.Symbol)
			case "lineas":
				que = p.tr("líneas ") + strconv.Itoa(v.FromLine) + "-" + strconv.Itoa(v.ToLine)
			}
			p.di("%s", partes(v.ID, linea(v.Project), linea(v.Path), que))
		}
	})
}

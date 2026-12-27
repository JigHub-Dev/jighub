package terminal

import (
	"net/http"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/enclaro"
)

// visibilidadEscrita traduce a lo que entiende la API lo que se escribe en español, como en «organizacion visibilidad».
var visibilidadEscrita = map[string]string{
	"publico": authz.VisPublic, "público": authz.VisPublic, "publica": authz.VisPublic, "pública": authz.VisPublic, "public": authz.VisPublic,
	"privado": "private", "privada": "private", "private": "private", "interno": "internal", "interna": "internal", "internal": "internal",
}

// proyectoVisibilidad cambia quién puede ver un proyecto.
func (p *peticion) proyectoVisibilidad() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	visibilidad := p.args[1]
	if v, ok := visibilidadEscrita[strings.ToLower(visibilidad)]; ok {
		visibilidad = v
	}
	in := map[string]any{"visibility": visibilidad}
	if v := comas(p.valores["permitir-secretos"]); len(v) > 0 {
		in["allow_secrets"] = v
	}
	return hecho(p, http.MethodPut, ruta+"/visibility", nil, in,
		func(r struct {
			Org          string `json:"org"`
			Slug         string `json:"slug"`
			Visibility   string `json:"visibility"`
			URL          string `json:"url"`
			ClosingInJig bool   `json:"closing_in_jig"`
			ClosedInJig  bool   `json:"closed_in_jig"`
		}) {
			p.di("%s/%s queda %s %s", linea(r.Org), linea(r.Slug), p.enClaroVisibilidad(r.Visibility), linea(r.URL))
			if r.Visibility == authz.VisPublic {
				p.di("%s", enclaro.AlHacerPublico)
			}
			if r.ClosingInJig {
				p.di("En jig todavía se está cerrando; se reintenta solo.")
			}
			if r.ClosedInJig {
				p.di("En jig sigue cerrado: otra organización de esta instalación registró el mismo proyecto de jig y no lo tiene público.")
			}
		})
}

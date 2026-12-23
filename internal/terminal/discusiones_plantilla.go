package terminal

// «discusion plantilla»: el texto con el que empieza una categoría (.jighub/DISCUSSION_TEMPLATE/<categoría>.md), el mismo que
// la web pone en el formulario. Sale de GET …/contributing.

import (
	"net/url"
	"strings"
)

var ordenDiscusionPlantilla = orden{ruta: "discusion plantilla", args: "<org/proyecto> <categoría>", n: 2, hacer: (*peticion).discusionPlantilla,
	ayuda: "El texto con el que empieza una categoría, si el proyecto tiene plantilla para ella. Solo sale el texto: guárdalo,\nllénalo y ábrela con «discusion abrir»."}

func (p *peticion) discusionPlantilla() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/contributing", url.Values{}, func(c struct {
		Templates []struct {
			Category string `json:"category"`
			Body     string `json:"body"`
		} `json:"discussion_templates"`
	}) {
		var con []string
		for _, t := range c.Templates {
			if t.Category == p.args[1] {
				p.di("%s", limpiar(t.Body))
				return
			}
			con = append(con, linea(t.Category))
		}
		if len(con) == 0 {
			p.di("Este proyecto no tiene plantillas de discusión.")
			return
		}
		p.di("La categoría «%s» no tiene plantilla. Las tienen: %s.", linea(p.args[1]), strings.Join(con, ", "))
	})
}

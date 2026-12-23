package terminal

// «propuesta plantilla»: el texto de una plantilla de propuesta, el mismo que la web precarga en la descripción, para
// rellenarlo y mandarlo con --texto-de. Sale de GET …/contributing, que ya trae las heredadas del proyecto `perfil`.

import (
	"net/http"
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

var ordenPropuestaPlantilla = orden{ruta: "propuesta plantilla", args: "<org/proyecto>", opts: "[--plantilla ID]", n: 1, valores: []string{"plantilla"}, hacer: (*peticion).propuestaPlantilla,
	ayuda: "El texto de una plantilla de propuesta, para rellenarlo. Sin --plantilla, el de la de siempre o el de la única que haya; con varias y\nninguna de siempre, las nombra. Solo sale el texto: guárdalo, llénalo y ábrela con «propuesta abrir … --texto-de»."}

type plantillaDePropuesta struct {
	ID    string `json:"template"`
	Name  string `json:"name"`
	About string `json:"about"`
	Body  string `json:"body"`
}

func (p *peticion) propuestaPlantilla() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	datos, err := p.api(http.MethodGet, base+"/contributing", nil, nil)
	if err != nil {
		return err
	}
	pedida := strings.TrimSpace(p.valores["plantilla"])
	return pintarRespuesta(p, datos, func(x struct {
		Templates []plantillaDePropuesta `json:"templates"`
	}) {
		if len(x.Templates) == 0 {
			p.di("Este proyecto no tiene plantillas de propuesta.")
			return
		}
		buscada := pedida
		if buscada == "" {
			buscada = "predeterminada"
			if len(x.Templates) == 1 {
				buscada = x.Templates[0].ID
			}
		}
		if i := slices.IndexFunc(x.Templates, func(t plantillaDePropuesta) bool { return t.ID == buscada }); i >= 0 {
			p.di("%s", limpiar(x.Templates[i].Body))
			return
		}
		if pedida != "" {
			p.di("No tiene la plantilla «%s». Tiene:", linea(pedida))
		}
		for _, t := range x.Templates {
			p.di("%s", partes(linea(t.ID), linea(t.Name), linea(t.About)))
		}
		p.di("El texto de una: %s propuesta plantilla %s --plantilla ID", terminalid.Nombre, linea(p.args[0]))
	})
}

package terminal

// Quién participa en una conversación.

import (
	"strconv"
	"strings"
)

func ordenesParticipantes() []orden {
	return []orden{
		{ruta: "participantes", args: "<org/proyecto> <issue|propuesta|discusion> <número>", n: 3, hacer: (*peticion).participantes,
			ayuda: "Quién abrió la conversación, quién comentó y quién dio un veredicto."},
	}
}

type participantesJSON struct {
	Participants []struct {
		Handle   string `json:"handle"`
		Kind     string `json:"kind"`
		Author   bool   `json:"author"`
		Reviewed bool   `json:"reviewed"`
		Comments int    `json:"comments"`
	} `json:"participants"`
}

func (p *peticion) participantes() error {
	ruta, err := p.rutaDeResumen()
	if err != nil {
		return err
	}
	return leer(p, strings.TrimSuffix(ruta, "/summary")+"/participants", nil, func(d participantesJSON) {
		if len(d.Participants) == 0 {
			p.di("Nadie participa todavía.")
			return
		}
		for _, x := range d.Participants {
			marcas := []string{linea(x.Handle)}
			if x.Kind == "agent" {
				marcas = append(marcas, "agente")
			}
			if x.Author {
				marcas = append(marcas, p.tr("la abrió"))
			}
			if x.Reviewed {
				marcas = append(marcas, "dio veredicto")
			}
			marcas = append(marcas, "comentarios: "+strconv.Itoa(x.Comments))
			p.di("%s", partes(marcas...))
		}
	})
}

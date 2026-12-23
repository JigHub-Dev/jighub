package terminal

// «jh cupo»: cuántas peticiones quedan antes de que el servidor frene, para que un programa vaya a su ritmo.

import (
	"strconv"
	"time"
)

func ordenesCupo() []orden {
	return []orden{
		{ruta: "cupo", hacer: (*peticion).cupo, ayuda: "Cuántas peticiones te quedan este minuto y cuándo se repone. Preguntarlo no gasta. Los topes de cambios de un agente son «limites»."},
	}
}

type ventanaCupo struct {
	Limit     int   `json:"limit"`
	Remaining int   `json:"remaining"`
	Used      int   `json:"used"`
	Reset     int64 `json:"reset"`
}

func (v ventanaCupo) String() string {
	if v.Limit <= 0 {
		return "sin tope"
	}
	return "quedan " + strconv.Itoa(v.Remaining) + " de " + strconv.Itoa(v.Limit) + " por minuto, se repone " + fecha(time.Unix(v.Reset, 0))
}

func (p *peticion) cupo() error {
	return leer(p, "/api/v1/rate_limit", nil, func(x struct {
		Resources struct {
			Core          ventanaCupo  `json:"core"`
			Agent         *ventanaCupo `json:"agent"`
			OrgAgents     *ventanaCupo `json:"org_agents"`
			Organizations []struct {
				Org string `json:"org"`
				ventanaCupo
			} `json:"organizations"`
		} `json:"resources"`
	}) {
		p.di("Cupo: %s", x.Resources.Core)
		if a := x.Resources.Agent; a != nil {
			p.di("Tu parte como agente: %s", *a)
		}
		if a := x.Resources.OrgAgents; a != nil {
			p.di("Común de los agentes de la organización: %s", *a)
		}
		for _, o := range x.Resources.Organizations {
			p.di("Organización %s: %s", linea(o.Org), o.ventanaCupo)
		}
	})
}

package terminal

// `jh esperar despliegue`: lo que un guion pone entre pedir un despliegue y aplicarlo. Sin --fin, sale con 0 solo cuando
// está autorizado y ya no le toca esperar; con --fin, cuando terminó bien.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"jighub/internal/espera"
)

func (p *peticion) esperarDespliegue() error {
	ruta, err := p.despliegueRuta()
	if err != nil {
		return err
	}
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta, nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x struct {
			despliegue
			Approvals int    `json:"approvals"`
			Required  int    `json:"approvals_required"`
			Waiting   string `json:"waiting"`
		}
		if json.Unmarshal(datos, &x) != nil || x.State == "" {
			return vistazo{}, noSeEntiende()
		}
		v := vistazo{datos: datos, pinta: func() { p.di("%s", x.despliegue) }}
		rechazo := func(motivo, por string) { v.acabo, v.err, v.motivo = true, fallo(salidaRechazo, por), motivo }
		switch x.State {
		case "pedido":
			v.falta = p.tr("el visto bueno de una persona, en la web")
			if x.Required > 1 {
				v.falta = fmt.Sprintf(p.tr("los vistos buenos (%d de %d), en la web"), x.Approvals, x.Required)
			}
		case "autorizado":
			switch {
			case p.marcas["fin"]:
				v.falta = p.tr("que alguien lo aplique")
			case x.Waiting != "":
				v.falta = strings.TrimSuffix(linea(x.Waiting), ".")
			default:
				v.acabo, v.motivo = true, espera.MotivoDespliegueListo
			}
		case "en_curso":
			if p.marcas["fin"] {
				v.falta = p.tr("que termine")
			} else {
				rechazo(espera.MotivoDespliegueEnCurso, p.tr("Ya está en curso: no lo apliques otra vez."))
			}
		case "correcto":
			if p.marcas["fin"] {
				v.acabo, v.motivo = true, espera.MotivoDesplegado
			} else {
				rechazo(espera.MotivoDespliegueHecho, p.tr("Ya terminó bien: no lo apliques otra vez."))
			}
		default: // fallido, rechazado, cancelado
			rechazo(espera.MotivoDespliegueMal, p.tr("El despliegue quedó ")+p.enClaro(x.State)+".")
		}
		return v, nil
	})
}

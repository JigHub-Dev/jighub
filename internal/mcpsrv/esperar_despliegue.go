package mcpsrv

// wait_for con for=deployment: las mismas condiciones que «jh esperar despliegue».

import (
	"context"
	"fmt"
	"strings"

	"jighub/internal/espera"
)

func (s *session) watchDeployment(path string, finished bool) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var d deploymentData
		if err := s.read(ctx, path, &d); err != nil {
			return sight{}, err
		}
		v := sight{page: d.URL, detail: []string{fmt.Sprintf("@%d en %s: %s.", d.Tx, d.Environment, enClaro(d.State))}}
		switch d.State {
		case "":
			return sight{}, errNotUnderstood
		case "pedido":
			v.pending = "el visto bueno de una persona, en la web"
			if d.Required > 1 {
				v.pending = fmt.Sprintf("los vistos buenos (%d de %d), en la web", d.Approvals, d.Required)
			}
		case "autorizado":
			switch {
			case finished:
				v.pending = "que alguien lo aplique"
			case d.Waiting != "":
				v.pending = "que pueda empezar"
				v.detail = append(v.detail, strings.TrimSpace(d.Waiting))
			default:
				v.done, v.reason = "está autorizado y puede empezar.", espera.MotivoDespliegueListo
			}
		case "en_curso":
			if finished {
				v.pending = "que termine"
			} else {
				v.failed, v.reason = "ya está en curso: no lo apliques otra vez.", espera.MotivoDespliegueEnCurso
			}
		case "correcto":
			if finished {
				v.done, v.reason = "el despliegue terminó bien.", espera.MotivoDesplegado
			} else {
				v.failed, v.reason = "ya terminó bien: no lo apliques otra vez.", espera.MotivoDespliegueHecho
			}
		default: // fallido, rechazado, cancelado
			v.failed, v.reason = "el despliegue quedó "+enClaro(d.State)+".", espera.MotivoDespliegueMal
		}
		return v, nil
	}
}

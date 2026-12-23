package terminal

// JH_PROYECTO, como GH_REPO: el proyecto que se da por dicho cuando una orden empieza por él y se escribe todo menos él.

import (
	"strings"

	"jighub/internal/terminalid"
)

var variableProyecto = strings.ToUpper(terminalid.Nombre) + "_PROYECTO"

// conProyecto antepone el del entorno si falta justo un argumento y es el proyecto. Lo escrito manda siempre.
func (p *peticion) conProyecto(o orden, sueltos []string) ([]string, error) {
	dicho := p.e.Var(variableProyecto)
	if dicho == "" || !empiezaPorProyecto(o) || len(sueltos) != o.n-1 {
		return sueltos, nil
	}
	if !reProyecto.MatchString(dicho) {
		return nil, uso(variableProyecto + " se escribe organización/proyecto.")
	}
	p.proyectoPuesto = dicho + " (" + variableProyecto + ")"
	return append([]string{dicho}, sueltos...), nil
}

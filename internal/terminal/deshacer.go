package terminal

import (
	"strings"

	"jighub/internal/terminalid"
)

// paraDeshacer dice, tras crear algo, la orden que lo quita. Los argumentos van limpios; una opción («--apagar») va como
// un argumento más.
func (p *peticion) paraDeshacer(orden string, args ...string) {
	for i := range args {
		args[i] = linea(args[i])
	}
	p.di("Para deshacerlo: %s %s %s", terminalid.Nombre, orden, strings.Join(args, " "))
}

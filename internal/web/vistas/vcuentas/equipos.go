package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// accessLine dice en una frase a qué se llega: «proyecto (rol), …».
func accessLine(rows []vbase.TeamAccessRow) string {
	if len(rows) == 0 {
		return "Ningún proyecto hoy."
	}
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = r.Name + " (" + r.Role.Label() + ")"
	}
	return strings.Join(parts, ", ") + "."
}

// teamDeleteWarning es lo que pregunta el botón de borrar.
func teamDeleteWarning(vm *vbase.TeamVM) string {
	msg := "Se borra el equipo y los accesos que daba a proyectos."
	if len(vm.Children) > 0 {
		var names []string
		for _, c := range vm.Children {
			names = append(names, c.Name)
		}
		msg += " Sus subequipos (" + strings.Join(names, ", ") + ") quedan sin padre y pierden lo que heredaban de él."
	}
	return msg + " ¿Borrarlo?"
}

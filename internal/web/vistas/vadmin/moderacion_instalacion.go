package vadmin

import (
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

// InstanceAppealsVM es la lista de apelaciones de toda la instalación.
type InstanceAppealsVM struct {
	vbase.Page
	Appeals []vbase.AppealRowVM
	Open    int
}

// appealsLinkLabel es el texto del enlace desde la cola de la instalación.
func appealsLinkLabel(open int) string {
	switch open {
	case 0:
		return "Apelaciones"
	case 1:
		return "Apelaciones: 1 abierta"
	}
	return "Apelaciones: " + strconv.Itoa(open) + " abiertas"
}

// openCount es «1 abierta» o «3 abiertas».
func openCount(n int) string {
	if n == 1 {
		return "1 abierta"
	}
	return strconv.Itoa(n) + " abiertas"
}

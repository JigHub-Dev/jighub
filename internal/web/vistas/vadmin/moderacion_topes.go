package vadmin

import (
	"strconv"
)

// capText es un tope en el formulario: vacío si no hay.
func capText(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

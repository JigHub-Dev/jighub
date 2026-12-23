package vadmin

import (
	"strconv"
)

// limitValue es lo que enseña el campo de un tope: vacío si no lo hay.
func limitValue(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

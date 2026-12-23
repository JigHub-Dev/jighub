package vtrabajo

import (
	"slices"
	"strconv"
)

// archiveAfterOptions son los plazos que ofrece el desplegable; el que ya tenga el tablero (puesto por la API) sale también.
func archiveAfterOptions(current int) []int {
	out := []int{0, 7, 14, 30, 90, 180}
	if !slices.Contains(out, current) {
		out = append(out, current)
		slices.Sort(out)
	}
	return out
}

func archiveAfterText(days int) string {
	switch days {
	case 0:
		return "Nunca"
	case 1:
		return "Un día después de cerrarse"
	}
	return strconv.Itoa(days) + " días después de cerrarse"
}

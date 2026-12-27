package enclaro

import "fmt"

// PruebaDebilitada dice qué le pasó a una prueba (las clases de internal/debilitadas); before y after son las comprobaciones o
// los casos que tenía y los que quedan.
func PruebaDebilitada(clase string, before, after int) string {
	switch clase {
	case "borrada":
		return "prueba borrada"
	case "saltada":
		return "prueba saltada"
	case "menos":
		return fmt.Sprintf("menos comprobaciones (de %d a %d)", before, after)
	case "casos":
		return fmt.Sprintf("menos casos (de %d a %d)", before, after)
	case "sola":
		return "corre sola y apaga las demás de su archivo"
	}
	return clase
}

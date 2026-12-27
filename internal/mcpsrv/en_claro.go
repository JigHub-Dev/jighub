package mcpsrv

// Los códigos en las frases, en español (internal/enclaro). Los argumentos de las herramientas siguen con su código.

import (
	"strings"

	"jighub/internal/enclaro"
)

// enClaro dice en masculino un código conocido; lo demás sale como llegó.
func enClaro(code string) string { return enclaro.M(code) }

// enClaraF es enClaro para lo femenino (propuesta, discusión, comprobación, ejecución...).
func enClaraF(code string) string { return enclaro.F(code) }

// estado es estadoEnClaro en el idioma de la ficha.
func (t *text) estado(state, status string) string {
	if !t.en {
		return estadoEnClaro(state, status)
	}
	if status == "" {
		return state
	}
	return strings.TrimPrefix(state+", "+status, ", ")
}

// estadoEnClaro junta el estado y la columna de un issue: «abierto, por hacer».
func estadoEnClaro(state, status string) string {
	if status == "" {
		return enClaro(state)
	}
	return strings.TrimPrefix(enClaro(state)+", "+enClaro(status), ", ")
}

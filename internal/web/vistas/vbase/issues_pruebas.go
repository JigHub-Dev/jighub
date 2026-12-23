package vbase

import (
	"jighub/internal/jigd"
	"time"
)

// esperaPruebas es cómo están ahora las pruebas de un proyecto en el que un `fixes` espera @verde.
type EsperaPruebas struct {
	Prueba   jigd.Pruebas
	Apagadas bool      // la verificación está apagada
	Vista    time.Time // con nadie que pruebe, la última señal de su máquina; cero si no tiene
}

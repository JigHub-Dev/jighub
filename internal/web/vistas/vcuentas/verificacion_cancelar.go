package vcuentas

import (
	"time"
)

// CancelNote es la corrida que alguien detuvo y todavía explica lo que se ve: mientras el proceso termina, o después, hasta que
// otra corrida anote un resultado. Cancelada no es fallida: jig no guarda nada de ella.
type CancelNote struct {
	Who      string // vacío para quien no es miembro
	At       time.Time
	Stopping bool // jig todavía la da por en marcha
}

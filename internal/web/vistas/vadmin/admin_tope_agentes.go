package vadmin

import (
	"jighub/internal/web/vistas/vbase"
)

// AdminAgentLimitVM es la página. Confirm no vacío: se está confirmando ese cambio.
type AdminAgentLimitVM struct {
	vbase.Page
	Handle              string
	Active, Base, Limit int // Base 0: la instalación no tiene tope
	Granted             bool
	Error               string
	Value               string
	Confirm             string // la frase del cambio que se va a hacer
	ConfirmN            string // "0": volver al de la instalación
}

package vadmin

import (
	"jighub/internal/web/vistas/vbase"
)

// AdminStorageVM es la página. Confirm no vacío: se está confirmando ese cambio.
type AdminStorageVM struct {
	vbase.Page
	Handle             string
	Used, Base, Limit  string
	Granted, Unlimited bool
	Error              string
	Value              string // lo escrito, en GB
	Confirm            string // la frase del cambio que se va a hacer
	ConfirmGB          string // "0": volver al de la instalación
}

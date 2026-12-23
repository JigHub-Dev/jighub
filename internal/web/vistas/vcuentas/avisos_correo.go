package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

// EmailConfirmVM es la pantalla a la que lleva el enlace de confirmación.
type EmailConfirmVM struct {
	vbase.Page
	Email string
	Token string
}

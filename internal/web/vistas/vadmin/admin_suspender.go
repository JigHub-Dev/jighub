package vadmin

import (
	"jighub/internal/web/vistas/vbase"
)

// AdminSuspendVM es la página de confirmación.
type AdminSuspendVM struct {
	vbase.Page
	Handles []string
	Reason  string
	Error   string
	Return  string
}

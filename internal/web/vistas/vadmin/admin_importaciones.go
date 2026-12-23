package vadmin

import (
	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vbase"
)

// AdminImportsVM es la lista y, con Confirm, la confirmación de quitar un apunte.
type AdminImportsVM struct {
	vbase.Page
	Rows    []onboarding.Leftover
	Confirm *onboarding.Leftover
}

package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

// OrgDeletionVM es la página de borrar la organización. Left es lo que hoy lo impide.
type OrgDeletionVM struct {
	vbase.OrgVM
	Left []string
}

package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

// ScimMarksVM es la pantalla Levantar una baja SCIM.
type ScimMarksVM struct {
	vbase.OrgVM
	Action string
}

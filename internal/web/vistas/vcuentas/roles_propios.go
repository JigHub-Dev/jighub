package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

// OrgRolesVM es la pestaña «Roles propios» de la organización.
type OrgRolesVM struct {
	vbase.OrgVM
	Items   []vbase.CustomRoleRow
	New     []vbase.CustomPermOpt
	CanEdit bool
}

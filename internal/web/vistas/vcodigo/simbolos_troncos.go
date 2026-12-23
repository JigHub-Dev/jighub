package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

// symOutlineURL es de dónde pide el panel el esquema del archivo que se mira.
func symOutlineURL(vm vbase.FileVM) string {
	u := vm.Proj.Base() + "/simbolos/archivo/@" + strconv.FormatUint(vm.Ref.Tx, 10) + "/" + vbase.EscPath(vm.Path)
	if vm.L.Trunk != "" {
		u += "?tronco=" + EscQuery(vm.L.Trunk)
	}
	return u
}

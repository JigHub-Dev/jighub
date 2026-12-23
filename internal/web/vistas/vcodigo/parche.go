package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// patchHref es la descarga de lo que compara la página.
func patchHref(vm CompareVM, ext string) string {
	href := vm.Base + "/comparar/" + vbase.RangeSeg(vm.Proj.Trunk, vm.A, vm.B) + "." + ext
	if vm.Path != "" {
		href += "?ruta=" + EscQuery(vm.Path)
	}
	return href
}

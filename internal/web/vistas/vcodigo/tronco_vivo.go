package vcodigo

import (
	"fmt"
	"jighub/internal/web/vistas/vbase"
)

// trunkPathLimit es cuántos cambios que tocan una ruta mira el filtro del tronco.
const TrunkPathLimit = 200

// newerHref es el enlace a la página más nueva (sin filtros): la última página no lleva cursor.
func NewerHref(base string, vm vbase.TrunkVM) string {
	if vm.Newer > vm.Status.Tip {
		return base + "/tronco"
	}
	return base + "/tronco?hasta=" + fmt.Sprint(vm.Newer)
}

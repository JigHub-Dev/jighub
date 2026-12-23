package vbase

import (
	"strconv"
)

// wholeAt es el crudo de un archivo en @tx, con {path} donde va la ruta.
func WholeAt(ref *ProjectRef, tx uint64) string {
	return CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: tx}.Raw("") + "{path}"
}

// viewAt es la página de un archivo en @tx, con {path} donde va la ruta: la isla enlaza cada archivo del diff.
func ViewAt(ref *ProjectRef, tx uint64) string {
	return CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: tx}.File("") + "{path}"
}

// propWhole es lo mismo en una propuesta, cuyos archivos no están en ningún @N; pide sesión, como comparar por celdas.
func PropWhole(vm PropVM) string {
	if vm.CV.User == nil {
		return ""
	}
	return vm.Base() + "/diff.json?v=" + strconv.Itoa(vm.P.Rev) + "&entero=1&archivo={path}"
}

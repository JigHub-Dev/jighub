package vbase

import "strconv"

// Un archivo de más de LargoDesde líneas llega con color solo en sus primeros trozos. El resto viene en la misma página como
// texto plano, un elemento por línea (así «Buscar en la página», #L y la vista sin JavaScript alcanzan el archivo entero), y cada
// tramo se cambia por el pintado al acercarse a la pantalla.
const (
	LargoDesde    = 1500
	trozosDeEntre = 3 // trozos que llegan pintados
	trozosTramo   = 5 // trozos que se piden de una vez
)

// Pintados es cuántos trozos llegan con color.
func (vm FileVM) Pintados() int {
	if vm.Llanas == nil {
		return vm.Chunks
	}
	return min(trozosDeEntre, vm.Chunks)
}

// Tramos es cuántos tramos quedan por pintar; se numeran desde 1.
func (vm FileVM) Tramos() int { return (vm.Chunks - vm.Pintados() + trozosTramo - 1) / trozosTramo }

// TramoTrozos son los trozos [a, b) del tramo k.
func (vm FileVM) TramoTrozos(k int) (a, b int) {
	a = trozosDeEntre + (k-1)*trozosTramo
	return a, min(a+trozosTramo, vm.Chunks)
}

// TramoHref es de dónde se pide el tramo k.
func (vm FileVM) TramoHref(k int) string {
	q := vm.TramoQuery
	if q != "" {
		q += "&"
	}
	return vm.L.File(vm.Path) + "?" + q + "tramo=" + strconv.Itoa(k)
}

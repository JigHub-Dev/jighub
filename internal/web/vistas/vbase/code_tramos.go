package vbase

import (
	"strconv"
	"strings"
)

// Un archivo de más de LargoDesde líneas llega con color solo en sus primeros trozos. El resto viene en la misma página como
// texto plano, un bloque por trozo (así «Buscar en la página», #L y la vista sin JavaScript alcanzan el archivo entero), y cada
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

// TrozoLlano es el HTML de las líneas [a, b) sin pintar: el texto en un bloque y, en data-a y data-n, la primera y la última.
// Con un elemento por línea, miles de filas costaban al navegador más que el resto de la página; web/src/js/llanas.js las arma
// cuando hacen falta y tramos.js escribe la columna de números, que viajando en la página pesaba la quinta parte de ella. Sin
// JavaScript, el <noscript> pone una lista que numera y da las anclas de #L; con él no es más que un texto. Llanas ya viene escapado.
func (vm FileVM) TrozoLlano(a, b int) string {
	var texto, anclas strings.Builder
	for i := a; i < b; i++ {
		texto.WriteString(vm.Llanas[i] + "\n")
		anclas.WriteString(`<li id="L` + LineNum(vm.First+i) + `">`)
	}
	primera := LineNum(vm.First + a)
	// El navegador se come el primer salto tras <pre>: va uno de más para no perder una primera línea en blanco.
	return `<div class="trozo llano" data-a="` + primera + `" data-n="` + LineNum(vm.First+b-1) + `"><b aria-hidden="true"></b><pre>` + "\n" +
		texto.String() + `</pre><noscript><ol start="` + primera + `">` + anclas.String() + "</ol></noscript></div>"
}

// TramoHref es de dónde se pide el tramo k.
func (vm FileVM) TramoHref(k int) string {
	q := vm.TramoQuery
	if q != "" {
		q += "&"
	}
	return vm.L.File(vm.Path) + "?" + q + "tramo=" + strconv.Itoa(k)
}

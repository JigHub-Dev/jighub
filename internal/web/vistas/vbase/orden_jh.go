package vbase

// La orden de jh que lee en la terminal lo que se mira en la página.

import (
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

// ordenDe es «jh verbo organización/proyecto args»; base es la ruta del proyecto (ProjectRef.Base).
func OrdenDe(verbo, base string, args ...string) string {
	out := terminalid.Nombre + " " + verbo + " " + strings.TrimPrefix(base, "/")
	for _, a := range args {
		out += " " + PalabraDeOrden(a)
	}
	return out
}

// conTronco pone «principal» al punto que no nombra tronco: «comparar» lo pide cuando los dos son de troncos distintos.
func ConTronco(punto string) string {
	if strings.HasPrefix(punto, "@") {
		return "principal" + punto
	}
	return punto
}

// ordenDeComparacion es la de «de a a b»; la orden pide el menor primero. Vacía si no hay dos puntos distintos o la ruta no se puede
// pegar en una terminal.
func OrdenDeComparacion(base, tronco string, a, b uint64, ruta string) string {
	if a == 0 || b == 0 || a == b || !RutaParaOrden(ruta) {
		return ""
	}
	out := OrdenDe("comparar", base, "@"+strconv.FormatUint(min(a, b), 10), "@"+strconv.FormatUint(max(a, b), 10))
	if ruta != "" {
		out += " --ruta " + PalabraDeOrden(ruta) + " --diff"
	}
	if tronco != "" {
		out += " --tronco " + PalabraDeOrden(tronco)
	}
	return out
}

// ordenDeCambio es la del @N; en la pestaña «Archivos», con su diff.
func OrdenDeCambio(proj *ProjectRef, tx uint64, tab string) string {
	out := terminalid.Nombre + " cambio ver " + strings.TrimPrefix(proj.Base(), "/") + " @" + strconv.FormatUint(tx, 10)
	if tab == "archivos" {
		out += " --diff"
	}
	if proj.Trunk != "" {
		out += " --tronco " + PalabraDeOrden(proj.Trunk)
	}
	return out
}

// ordenDePropuesta es la de la propuesta; en la pestaña «Archivos», su diff entero.
func OrdenDePropuesta(proj *ProjectRef, numero int, tab string) string {
	que := " propuesta ver "
	if tab == "archivos" {
		que = " propuesta diff "
	}
	return terminalid.Nombre + que + strings.TrimPrefix(proj.Base(), "/") + " " + Nstr(numero)
}

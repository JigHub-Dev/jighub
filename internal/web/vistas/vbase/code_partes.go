package vbase

import (
	"strconv"
)

// PartsVM es por dónde va quien lee un archivo grande por partes.
type PartsVM struct {
	N, Count   int
	From, To   int    // líneas que se ven; 0 si esta parte no tiene ninguna
	Prev, Next string // direcciones; vacías en los extremos
	Action     string // la vista del archivo, para «Ir a la línea»
	Cut        bool   // una línea de más de dos partes, o demasiadas líneas: no se ve entera
}

// label dice qué parte es y qué líneas trae.
func (p PartsVM) Label() string {
	out := "Parte " + strconv.Itoa(p.N) + " de " + strconv.Itoa(p.Count)
	if p.To == 0 {
		return out + ": cae dentro de una línea muy larga."
	}
	return out + ": líneas " + Thousands(p.From) + " a " + Thousands(p.To) + "."
}

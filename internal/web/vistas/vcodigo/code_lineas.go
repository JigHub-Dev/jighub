package vcodigo

import (
	"strconv"
)

// LineQuoteVM es el dato del trozo citado.
type LineQuoteVM struct {
	Name, Path, Href string
	Ref              string // «@12», o «tronco@12»
	From, To         int    // las que se enseñan
	More             int    // líneas pedidas que no caben
	Rows             []QuoteRow
}

// QuoteRow es una línea citada; HTML ya va escapado.
type QuoteRow struct {
	N    int
	HTML string
}

// Span es «línea 3» o «líneas 3 a 9».
func (vm LineQuoteVM) Span() string {
	if vm.From == vm.To {
		return "línea " + strconv.Itoa(vm.From)
	}
	return "líneas " + strconv.Itoa(vm.From) + " a " + strconv.Itoa(vm.To)
}

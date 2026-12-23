package vbase

import (
	"strings"
)

// formatoVM es lo que la página dice de los cambios de la lista.
type formatoVM struct {
	Off    bool     // se pidió sin saltar
	Txs    []uint64 // cambios saltados en alguna línea
	Kept   []uint64 // de la lista y con líneas todavía
	Listed []uint64 // con Off: los de la lista que tienen líneas aquí
	Note   string
}

// formatoHref es la dirección del archivo con la autoría saltando (ver false) o sin saltar (ver true).
func (vm FileVM) FormatoHref(ver bool) string {
	return vm.authorshipHref(ver, vm.Movidas.Off)
}

// authorshipHref es la dirección del archivo con lo que la autoría salta o sigue.
func (vm FileVM) authorshipHref(asFormatted, asMoved bool) string {
	q := []string{}
	if asFormatted {
		q = append(q, "formato=ver")
	}
	if asMoved {
		q = append(q, "movidas=ver")
	}
	if vm.Source {
		q = append(q, "fuente=1")
	}
	if len(q) == 0 {
		return vm.L.File(vm.Path)
	}
	return vm.L.File(vm.Path) + "?" + strings.Join(q, "&")
}

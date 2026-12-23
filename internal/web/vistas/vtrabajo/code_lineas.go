package vtrabajo

import (
	"net/url"
	"strconv"
)

// carry conserva el título y el texto con los que se llegó («Abrir issue» desde unas líneas) al elegir plantilla.
func (vm IssueNewVM) carry() string {
	q := url.Values{}
	if vm.Title != "" {
		q.Set("titulo", vm.Title)
	}
	if vm.From != "" {
		q.Set("desde", vm.From) // la cita se vuelve a armar: entera no cabe en la dirección
	} else if vm.CopyOf > 0 {
		q.Set("copia", strconv.Itoa(vm.CopyOf))
	} else if vm.Body != "" {
		q.Set("cuerpo", vm.Body)
	}
	if len(q) == 0 {
		return ""
	}
	return "&" + q.Encode()
}

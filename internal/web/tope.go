package web

import (
	"net/http"
	"strconv"
)

// Tope de tarjetas por columna de un tablero (y de ítems por iteración en la hoja de ruta): con miles de issues no se pintan
// todos. «Mostrar más» vuelve a pedir la página con `tope` doblado, hasta columnMax; de ahí en adelante se filtra.
const (
	columnCap = 100
	columnMax = 1000
)

func columnLimit(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("tope"))
	return min(max(n, columnCap), columnMax)
}

// moreHref es la misma página con el tope doblado; vacío cuando ya está en el máximo.
func moreHref(r *http.Request, limit int) string {
	if limit >= columnMax {
		return ""
	}
	q := r.URL.Query()
	q.Set("tope", strconv.Itoa(min(limit*2, columnMax)))
	return r.URL.Path + "?" + q.Encode()
}

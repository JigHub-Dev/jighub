package web

import (
	"math"
	"net/http"
	"strconv"
)

// Primera tanda de tarjetas por columna del tablero de issues: con miles no se pintan todas de entrada. «Mostrar más» vuelve a
// pedir la página con `tope` doblado, hasta llegar a todas.
const columnCap = 100

// columnLimit es el tope que se pide con `tope`, como poco columnCap. Cabe en un int32, que es lo que admiten las consultas.
func columnLimit(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("tope"))
	return min(max(n, columnCap), math.MaxInt32)
}

// moreHref es la misma página con el tope doblado.
func moreHref(r *http.Request, limit int) string {
	q := r.URL.Query()
	q.Set("tope", strconv.Itoa(min(limit, math.MaxInt32/2)*2))
	return r.URL.Path + "?" + q.Encode()
}

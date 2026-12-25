package web

import (
	"math"
	"net/http"
	"strconv"
)

// Primera tanda de tarjetas por columna de un tablero (y de ítems del cronograma): con miles no se pintan todos de entrada.
// «Mostrar más» vuelve a pedir la página con `tope` doblado, hasta llegar a todos. La tabla y los informes empiezan con la suya.
const columnCap = 100

// pageLimit es el tope que se pide con `tope`, como poco first. Cabe en un int32, que es lo que admiten las consultas.
func pageLimit(r *http.Request, first int) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("tope"))
	return min(max(n, first), math.MaxInt32)
}

func columnLimit(r *http.Request) int { return pageLimit(r, columnCap) }

// moreHref es la misma página con el tope doblado.
func moreHref(r *http.Request, limit int) string {
	q := r.URL.Query()
	q.Set("tope", strconv.Itoa(min(limit, math.MaxInt32/2)*2))
	return r.URL.Path + "?" + q.Encode()
}

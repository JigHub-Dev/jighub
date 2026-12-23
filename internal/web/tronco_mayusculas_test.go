package web_test

import "testing"

// El filtro por agente del Tronco y de la búsqueda no distingue mayúsculas.
func TestTroncoAgenteSinMayusculas(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		b := body(e.get(t, "/equipo/jig/tronco?agente=LUIS"))
		mustContain(t, "tronco", b, "A llama a x")
		notContain(t, "tronco", b, "añade B")
		mustContain(t, "búsqueda", body(e.get(t, "/equipo/jig/buscar?q=agente%3ALUIS")), "A llama a x")
	})
}

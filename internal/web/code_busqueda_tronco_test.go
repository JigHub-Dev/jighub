package web_test

import "testing"

// La búsqueda de texto en otro tronco lee su árbol y enlaza a sus archivos; lo de principal no se mezcla.
func TestBuscarEnOtroTronco(t *testing.T) {
	e := newTrunkEnv(t)
	for _, url := range []string{"/equipo/jig/buscar?modo=texto&q=solo&tronco=v1", "/equipo/jig/buscar?modo=texto&q=solo&en=v1@3"} {
		b := body(e.get(t, url))
		mustContain(t, url, b, "Buscando en el tronco v1", "notas.txt", "/equipo/jig/archivo/v1@3/notas.txt")
	}
	notContain(t, "principal", body(e.get(t, "/equipo/jig/buscar?modo=texto&q=solo")), "notas.txt")
	mustContain(t, "agente", body(e.get(t, "/equipo/jig/buscar?modo=texto&q=solo+agente:maria&tronco=v1")), "notas.txt")
	notContain(t, "otro agente", body(e.get(t, "/equipo/jig/buscar?modo=texto&q=solo+agente:x&tronco=v1")), "/equipo/jig/archivo/v1@3/notas.txt")
}

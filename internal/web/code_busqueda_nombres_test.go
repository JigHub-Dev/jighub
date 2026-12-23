package web_test

import "testing"

// La búsqueda de texto enseña además los archivos que se llaman así, con su enlace permanente.
func TestBusquedaEnseñaArchivosPorNombre(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	b := body(e.get(t, B+"&q=db"))
	mustContain(t, "por nombre", b, "Archivos que se llaman así", `href="/equipo/jig/archivo/@2/internal/db/db.go"`)
	b = body(e.get(t, B+"&q=f0"))
	mustContain(t, "con tope", b, "6 de 10")
	b = body(e.get(t, B+"&q=agujas"))
	notContain(t, "solo la carpeta no es el nombre", b, "Archivos que se llaman así")
	b = body(e.get(t, B+"&q=db&re=1"))
	notContain(t, "con expresión regular", b, "Archivos que se llaman así")
	b = body(e.get(t, B+"&q=db+ruta:*.md"))
	notContain(t, "respeta los filtros", b, "Archivos que se llaman así")
}

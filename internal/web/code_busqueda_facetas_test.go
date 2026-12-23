package web_test

import "testing"

// Con resultados en varios sitios, la búsqueda propone acotar por lenguaje y por carpeta.
func TestBusquedaProponeAcotar(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	// «id» está en main.go, README.md e internal/db/db.go: reparte por lenguaje y por carpeta.
	b := body(e.get(t, B+"&q=id"))
	mustContain(t, "facetas", b, "Acotar por lenguaje", "Acotar por carpeta", "internal/", "lenguaje%3Ago", "ruta%3Ainternal%2F%2A%2A")
	b = body(e.get(t, B+"&q=func+lenguaje:go+ruta:internal"))
	notContain(t, "ya filtrado", b, "Acotar por lenguaje", "Acotar por carpeta")
}

// Desde una carpeta, la búsqueda se abre con su filtro puesto.
func TestBuscarEnUnaCarpeta(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	mustContain(t, "enlace", body(e.get(t, "/equipo/jig/arbol/internal/web")), "Buscar en esta carpeta", "carpeta=internal%2Fweb")
	b := body(e.get(t, B+"&carpeta=internal%2Fweb"))
	mustContain(t, "caja", b, `value="ruta:internal/web/** "`, "Busca texto exacto en el código")
}

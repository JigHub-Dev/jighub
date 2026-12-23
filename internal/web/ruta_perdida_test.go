package web_test

import "testing"

// Un «no está» dice qué fue de la ruta y lleva a la última versión.
func TestNoEstaDiceQueFueDeLaRuta(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("luis", "borra a.go", "a.go", "", true)                  // @3
	toy.externo("luis", "otro a.go", "sub/a.go", "package sub\n", false) // @4

	expect(t, e.get(t, "/equipo/jig/archivo/a.go"), 404, "Ese archivo no existe en @4", "@3 lo borró; la última versión está en @2.",
		`href="/equipo/jig/archivo/@2/a.go"`, `href="/equipo/jig/cambio/3"`, `href="/equipo/jig/historia/a.go"`)
	// Con otras mayúsculas o en otra carpeta, se proponen los que se llaman igual.
	expect(t, e.get(t, "/equipo/jig/archivo/lib/A.go"), 404, `href="/equipo/jig/archivo/sub/a.go"`)
}

// Un enlace permanente a una versión vieja ofrece ir a la de ahora.
func TestArchivoViejoLlevaALaPunta(t *testing.T) {
	e, _ := newEdEnv(t)

	expect(t, e.get(t, "/equipo/jig/archivo/@1/a.go"), 200, "Ver la punta", `href="/equipo/jig/archivo/a.go"`, `href="/equipo/jig/comparar/@1..@2?ruta=a.go"`)
}

// La dirección de carpeta de un archivo lleva al archivo, como la de archivo de una carpeta lleva a la carpeta.
func TestCarpetaQueEsArchivoLlevaAlArchivo(t *testing.T) {
	e, _ := newEdEnv(t)

	w := e.get(t, "/equipo/jig/arbol/a.go")
	if to := w.Header().Get("Location"); w.Code != 303 || to != "/equipo/jig/archivo/a.go" {
		t.Fatalf("%d %q", w.Code, to)
	}
}

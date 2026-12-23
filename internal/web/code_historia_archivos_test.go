package web_test

import "testing"

func TestHistoriaDeCarpetaNombraLosArchivos(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"pkg/uno.go": "package pkg\n", "pkg/dos.go": "package pkg\n"}) // @3

	expect(t, e.get(t, "/equipo/jig/historia/pkg"), 200, `title="Qué cambió en pkg/uno.go en @3"`, ">dos.go</a>")
}

// Comparar dos @N de una carpeta lista los cambios que la tocaron, y su historia deja elegir los dos puntos.
func TestCompararUnaCarpeta(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"pkg/uno.go": "package pkg\n"})              // @3
	toy.poner(map[string]string{"pkg/uno.go": "package pkg\n\nvar X = 1\n"}) // @4

	expect(t, e.get(t, "/equipo/jig/historia/pkg"), 200, "Comparar las elegidas")
	expect(t, e.get(t, "/equipo/jig/comparar/@3..@4?ruta=pkg"), 200, "Cambios incluidos", "Historia de la carpeta")
}

func TestHistoriaEnlazaLasPropuestasDeLaRuta(t *testing.T) {
	e, _ := newEdEnv(t)
	expect(t, e.get(t, "/equipo/jig/historia/a.go"), 200, `href="/equipo/jig/propuestas?q=ruta:a.go"`)
}

// Cada fila lleva al código en ese @N; la de un borrado, a la última versión.
func TestHistoriaLlevaAlCodigoDeCadaCambio(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"pkg/uno.go": "package pkg\n"}) // @3
	toy.externo("luis", "borra a.go", "a.go", "", true)         // @4

	expect(t, e.get(t, "/equipo/jig/historia/pkg"), 200, `href="/equipo/jig/arbol/@3/pkg"`)
	expect(t, e.get(t, "/equipo/jig/historia/a.go"), 200, "Ver antes de borrarlo", `href="/equipo/jig/archivo/@3/a.go"`)
}

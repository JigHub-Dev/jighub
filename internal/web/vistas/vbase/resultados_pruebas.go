package vbase

import (
	"jighub/internal/testresults"
	"strconv"
	"time"
)

// TestsVM es lo que un cambio o una propuesta enseñan de sus pruebas.
type TestsVM struct {
	Counts  testresults.Counts
	Rows    []TestRowV // las que fallaron, dieron error o fueron inestables
	More    int        // cuántas quedan sin salir
	Omitted int        // las que no cupieron en algún envío
}

type TestRowV struct {
	testresults.Result
	// Href lleva al archivo y la línea; vacío si el informe no decía dónde.
	Href string
	// Unstable: ha pasado y fallado sobre el mismo contenido alguna vez.
	Unstable bool
}

// ProjectTestsVM son las pruebas del proyecto en «Análisis».
type ProjectTestsVM struct {
	Unstable []testresults.Flaky
	Tx       uint64 // el @N más alto con resultados; 0 si solo los hay de propuestas
	Slow     []testresults.Result
}

// testTime es lo que tardó una prueba, para leerlo.
func testTime(ms int64) string {
	return (time.Duration(ms) * time.Millisecond).String()
}

// testName es cómo se nombra una prueba.
func testName(suite, class, name string) string {
	if class == "" {
		class = suite
	}
	if class == "" {
		return name
	}
	return class + " › " + name
}

// testPill es la etiqueta de un estado que no es «pasó».
func testPill(status int16) (kind, label string) {
	switch status {
	case 0:
		return "peligro", "Falla"
	case 1:
		return "peligro", "Error"
	}
	return "aviso", "Inestable"
}

func testWhere(path string, line int) string {
	if line > 0 {
		return path + ":" + strconv.Itoa(line)
	}
	return path
}

package resumenrev

// De qué es un archivo para quien mantiene una versión: lo que toca el programa frente a lo que solo son pruebas o
// documentación. Son convenciones de nombres y ante la duda es programa.

import (
	"path"
	"slices"
	"strings"

	"jighub/internal/symbols"
)

// Las zonas de un archivo o de un cambio.
const (
	AreaProgram = "program"
	AreaTests   = "tests"
	AreaDocs    = "docs"
)

// Areas son las zonas, para filtrar.
var Areas = []string{AreaProgram, AreaTests, AreaDocs}

var (
	// Solo estos nombres: una carpeta «spec» sin código suele ser la especificación de la API, que es del programa.
	testOnlyDirs = []string{"test", "tests", "__tests__", "testdata"}
	docNames     = []string{"license", "notice", "authors", "changelog", "contributing"}
)

// Area dice de qué es un archivo.
func Area(rel string) string {
	dirs := strings.Split(strings.ToLower(path.Dir(rel)), "/")
	if IsTest(rel) || slices.ContainsFunc(dirs, func(s string) bool { return slices.Contains(testOnlyDirs, s) }) {
		return AreaTests
	}
	name := strings.ToLower(path.Base(rel))
	switch path.Ext(name) {
	case ".md", ".markdown", ".rst", ".adoc":
		return AreaDocs
	case "":
		if slices.Contains(docNames, name) {
			return AreaDocs
		}
	}
	if dirs[0] == "docs" && symbols.LangOf(rel) == "" && !Lockfile(rel) {
		return AreaDocs
	}
	return AreaProgram
}

// AreaOf dice de qué es un cambio por sus archivos: programa si alguno lo es, pruebas si alguno es de pruebas y documentación
// si no. Vacío si no hay archivos.
func AreaOf(paths []string) string {
	out := ""
	for _, p := range paths {
		switch Area(p) {
		case AreaProgram:
			return AreaProgram
		case AreaTests:
			out = AreaTests
		case AreaDocs:
			if out == "" {
				out = AreaDocs
			}
		}
	}
	return out
}

// InArea dice si un cambio de zona got entra en el filtro want. El que no se sabe de qué es cuenta como programa.
func InArea(got, want string) bool { return got == want || got == "" && want == AreaProgram }

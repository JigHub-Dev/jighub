// Package marcado pasa lo corriente de reStructuredText (rst.go), AsciiDoc (asciidoc.go) y Org mode (org.go) a Markdown, para
// que un README en esos formatos se lea como se ve en GitHub. No son intérpretes enteros: secciones, listas, bloques de código, enlaces,
// imágenes, avisos y tablas (como texto). Lo que sale lo pinta el mismo renderizador que un README.md, que es quien sanea: un
// fallo aquí solo cambia cómo se ve.
//
// El archivo lo escribe cualquiera: cada búsqueda de un cierre mira como mucho maxSpan bytes, lo que añaden las referencias
// repetidas está topado y el sangrado anidado también.
package marcado

import (
	"context"
	"path"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// maxSource es el mayor texto que se convierte: lo que sale puede ser decenas de veces mayor.
const maxSource = 4 << 20

// convertir corre una conversión con su red (internal/ajeno); si no sale, lo que se lee es el aviso.
func convertir(src []byte, f func([]byte) []byte) []byte {
	out, err := ajeno.Analizar(context.Background(), "marcado", len(src), maxSource, ajeno.Plazo, func() ([]byte, error) { return f(src), nil })
	if err != nil {
		return []byte(textos.ProyectoBaseBSinAnalizar.En(idioma.ES) + "\n") // md.EnIdioma lo traduce al pintar
	}
	return out
}

// Converter es la conversión a Markdown que pide la ruta por su extensión (reStructuredText, AsciiDoc u Org); nil si no es de
// esos.
func Converter(name string) func([]byte) []byte {
	switch strings.ToLower(path.Ext(name)) {
	case ".rst":
		return FromRST
	case ".adoc", ".asciidoc":
		return FromAsciiDoc
	case ".org":
		return FromOrg
	}
	return nil
}

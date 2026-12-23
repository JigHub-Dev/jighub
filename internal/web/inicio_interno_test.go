package web

import (
	"strings"
	"testing"

	"jighub/internal/md"
)

// El título con el que empieza el README no se repite a la vista si es el nombre del proyecto, también dentro de una portada
// `jh-hero`, y su ancla sigue ahí.
func TestTituloRepetidoDelReadme(t *testing.T) {
	for _, c := range []struct {
		Src    string `json:"-"`
		oculto bool
	}{
		{"# Jig Hub\n\nTexto.\n", true},
		{"<div class=\"jh-hero\">\n\n![logo](l.png)\n\n# jighub\n\nUna frase.\n\n</div>\n", true},
		{"# Otra cosa\n\nTexto.\n", false},
		{"Antes hay texto.\n\n# jighub\n", false},
		{"## Instalar\n\n# jighub\n", false},
	} {
		doc, err := md.RenderReadme([]byte(c.Src), md.HTMLOptions{FileBase: "/e/p/archivo/@1", RawBase: "/e/p/crudo/@1"})
		if err != nil {
			t.Fatal(err)
		}
		got := hideRepeatedTitle(doc, "jighub")
		if strings.Contains(got, `<h2 class="sr"`) != c.oculto {
			t.Errorf("%q: %s", c.Src, got)
		}
		if c.oculto && !strings.Contains(got, `id="u-jig`) {
			t.Errorf("%q perdió su ancla: %s", c.Src, got)
		}
	}
}

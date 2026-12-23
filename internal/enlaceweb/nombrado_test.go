package enlaceweb

import (
	"strings"
	"testing"
)

// Lo que se nombra en la terminal da la dirección de su página.
func TestNombrado(t *testing.T) {
	for _, c := range []struct{ que, cual, cambio, tronco, want string }{
		{want: "/o/p"},
		{que: "@12", want: "/o/p/cambio/12"},
		{que: "v1@12", want: "/o/p/cambio/12?tronco=v1"},
		{que: "@3..@9", want: "/o/p/comparar/@3..@9"},
		{que: "v1@3..v2@9", want: "/o/p/comparar/v1@3..v2@9"},
		{que: "#7", want: "/o/p/issues/7"},
		{que: "propuesta", cual: "4", want: "/o/p/propuestas/4"},
		{que: "pagina", cual: "inicio", want: "/o/p/wiki/inicio"},
		{que: "src/a.go:3-9", cambio: "@7", want: "/o/p/archivo/@7/src/a.go#L3-L9"},
		{que: "docs/", want: "/o/p/arbol/docs"},
		{que: "buscar", cual: "func abrir", want: "/o/p/buscar?q=func+abrir"},
	} {
		e, ok := Nombrado("o/p", c.que, c.cual, c.cambio, c.tronco)
		got, hay := Direccion(s, e)
		if !ok || !hay || got != strings.ToLower(s)+c.want {
			t.Errorf("%q %q: %q %v %v", c.que, c.cual, got, ok, hay)
		}
	}
	for _, c := range [][2]string{{"issue", "x"}, {"a/../b", ""}, {"@12", "de más"}} {
		if e, ok := Nombrado("o/p", c[0], c[1], "", ""); ok {
			t.Errorf("%q: %+v", c, e)
		}
	}
}

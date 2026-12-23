package md_test

import (
	"strings"
	"testing"

	"jighub/internal/md"
)

func TestPinLineLinks(t *testing.T) {
	const at = "https://jighub.example"
	md.SetOrigin(at)
	t.Cleanup(func() { md.SetOrigin("") })
	tip := func(org, project, trunk string) (uint64, bool) {
		if project == "cerrado" { // quien escribe no lo lee
			return 0, false
		}
		if trunk == "version/1" {
			return 7, true
		}
		return 40, true
	}
	a := at + "/eq/pez/archivo/"
	for _, c := range []struct{ name, old, in, want string }{
		{"suelto", "", "mira " + a + "a/b.go#L3-L9.", "mira " + a + "@40/a/b.go#L3-L9."},
		{"entre ángulos", "", "<" + a + "b.go#L3>", "<" + a + "@40/b.go#L3>"},
		{"punta de otro tronco", "", a + "version~1@tip/b.go#L1", a + "version~1@7/b.go#L1"},
		{"ya fijado", "", a + "@3/b.go#L1", a + "@3/b.go#L1"},
		{"marcador", "", a + "@verde/b.go#L1", a + "@verde/b.go#L1"},
		{"sin líneas", "", a + "b.go", a + "b.go"},
		{"con consulta", "", a + "b.go?x=1#L1", a + "b.go?x=1#L1"},
		{"sin permiso", "", at + "/eq/cerrado/archivo/b.go#L1", at + "/eq/cerrado/archivo/b.go#L1"},
		{"otro sitio", "", "https://otro.example/eq/pez/archivo/b.go#L1", "https://otro.example/eq/pez/archivo/b.go#L1"},
		{"con palabras", "", "[aquí](" + a + "b.go#L1)", "[aquí](" + a + "b.go#L1)"},
		{"código en línea", "", "`" + a + "b.go#L1`", "`" + a + "b.go#L1`"},
		{"bloque vallado", "", "```\n" + a + "b.go#L1\n```", "```\n" + a + "b.go#L1\n```"},
		{"bloque sangrado", "", "x\n\n    " + a + "b.go#L1", "x\n\n    " + a + "b.go#L1"},
		{"lista", "", "- uno\n- " + a + "b.go#L1", "- uno\n- " + a + "@40/b.go#L1"},
		{"editar no mueve", a + "@12/b.go#L1", "otra vez " + a + "@12/b.go#L1", "otra vez " + a + "@12/b.go#L1"},
		{"reenviado sin @N", a + "@12/b.go#L1", a + "b.go#L1", a + "@12/b.go#L1"},
		{"ya estaba suelto", a + "b.go#L1", a + "b.go#L1 y más", a + "b.go#L1 y más"},
	} {
		if got := md.PinLineLinks(c.in, c.old, tip); got != c.want {
			t.Errorf("%s: %q, quería %q", c.name, got, c.want)
		}
	}
	// Con tope: un texto lleno de proyectos distintos no pregunta sin fin.
	var many strings.Builder
	for i := range 30 {
		many.WriteString(at + "/eq/p" + strings.Repeat("x", i+1) + "/archivo/b.go#L1\n")
	}
	asked := 0
	md.PinLineLinks(many.String(), "", func(string, string, string) (uint64, bool) { asked++; return 1, true })
	if asked != 10 {
		t.Errorf("preguntas: %d", asked)
	}
}

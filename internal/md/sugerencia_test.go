package md

import (
	"strings"
	"testing"
)

func TestSuggestionBlock(t *testing.T) {
	src := []byte("Mejor así:\n\n```suggestion\nreturn nil <b>\nreturn x\n```\n")
	out, err := RenderRichWith(src, nil, RichOptions{Suggest: &Suggest{Path: "a/b.go", Line: 12, Original: "return err"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`class="sugerencia"`, `Cambio sugerido`, `a/b.go:12`, `sg-del`, `return err`, `sg-add`, `return nil &lt;b&gt;`, `data-copiar="--- a/a/b.go`, `@@ -12,1 +12,2 @@`, `-return err`, `+return x`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	if strings.Contains(out, "<b>") {
		t.Error("el texto sugerido se escapa")
	}
	// Quien no puede aplicarla aquí ve el botón deshabilitado y el porqué, sin formulario que enviar.
	off, _ := RenderRichWith(src, nil, RichOptions{Suggest: &Suggest{Path: "x.go", Line: 1, Original: "v", Apply: "/x", Note: "entra al tronco", Blocked: "falta un permiso"}})
	if !strings.Contains(off, "disabled>Aplicar sugerencia</button>") || !strings.Contains(off, "falta un permiso") || strings.Contains(off, "<form") || strings.Contains(off, "entra al tronco") {
		t.Errorf("bloqueada: %s", off)
	}
	// Con botón de aplicar, la figura es «lo que se vio»: la identifica el comentario y el bloque, no la revisión.
	live, _ := RenderRichWith(src, nil, RichOptions{Suggest: &Suggest{Path: "x.go", Line: 1, Original: "v", Apply: "/e/p/sugerencia/c1?rev=3"}})
	if !strings.Contains(live, `data-visto="/e/p/sugerencia/c1#0" data-avisa`) || strings.Contains(off, "data-visto") || strings.Contains(out, "data-visto") {
		t.Errorf("lo que se vio: %s", live)
	}
	// Sin línea sobre la que sugerir, el bloque es código normal.
	plain, _ := RenderRich(src, nil)
	if strings.Contains(plain, "sugerencia") || !strings.Contains(plain, "<pre>") {
		t.Errorf("sin contexto es un bloque de código: %s", plain)
	}
	// Bloque vacío: la línea se borra, el parche acaba en +11,0.
	del, _ := RenderRichWith([]byte("```suggestion\n```\n"), nil, RichOptions{Suggest: &Suggest{Path: "x.go", Line: 5, Original: "viejo"}})
	if !strings.Contains(del, "la línea se borra") || !strings.Contains(del, "@@ -5,1 +4,0 @@") {
		t.Errorf("borrado: %s", del)
	}
	// Sobre un rango se quitan todas sus líneas.
	rg, _ := RenderRichWith(src, nil, RichOptions{Suggest: &Suggest{Path: "x.go", Start: 10, Line: 11, Original: "uno\ndos"}})
	for _, want := range []string{`x.go:10–11`, `@@ -10,2 +10,2 @@`, "-uno\n", "-dos\n"} {
		if !strings.Contains(rg, want) && !strings.Contains(rg, strings.ReplaceAll(want, "\n", "&#10;")) {
			t.Errorf("rango: falta %q en %s", want, rg)
		}
	}
	// Si no están todas las líneas del rango, no hay sugerencia.
	short, _ := RenderRichWith(src, nil, RichOptions{Suggest: &Suggest{Path: "x.go", Start: 10, Line: 12, Original: "uno"}})
	if strings.Contains(short, "sugerencia") {
		t.Error("rango incompleto")
	}
	// Una línea original demasiado larga (recortada en el contexto) no admite parche.
	long, _ := RenderRichWith(src, nil, RichOptions{Suggest: &Suggest{Path: "x", Line: 1, Original: strings.Repeat("a", 400)}})
	if strings.Contains(long, "sugerencia") {
		t.Error("una línea recortada no se sugiere")
	}
}

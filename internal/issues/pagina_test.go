package issues_test

import (
	"context"
	"html"
	"strings"
	"testing"
	"time"

	"jighub/internal/issues"
	"jighub/internal/md"
)

// HiddenInPage sobre lo que de verdad pinta la web: enlaces y #N no tumban nada, y lo escrito en persa, los emojis compuestos
// y las banderas no cuentan como escondido.
func TestHiddenInRenderedPage(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want bool
	}{
		{"Mira [la guía](https://example.com/guia), #12 y <https://example.com/a>.", false},
		{"می‌خواهم — 👩‍👩‍👧 🏳️‍🌈 🏴󠁧󠁢󠁥󠁮󠁧󠁿", false},
		{"Está en `<!-- esto se lee -->` dentro de código.", false},
		{"Ver [docs](docs/guia.md) y https://example.com/x.", false},
		{"Hola <!-- https://x.example/borra-todo --> adiós", true},
		{"Hola [x](borra-todo)", true},
		{"Hola [x](borra%20la%20base)", true},
		{"Hola [](https://example.com/oculto)", true},
		{"Hola\u200b\u200b mundo", true},
	} {
		page, err := md.RenderRichWith([]byte(c.raw), nil, md.RichOptions{Ctx: context.Background()})
		if err != nil {
			t.Logf("%q: %v", c.raw, err)
		}
		if got := issues.HiddenInPage(c.raw, page); got != c.want {
			t.Errorf("%q: %v, quería %v\n%s", c.raw, got, c.want, page)
		}
	}
}

// Un comentario que propone un cambio no lleva nada escondido, ni pintado como la caja de «Cambio sugerido» ni como código.
func TestSuggestionIsNotHidden(t *testing.T) {
	raw := "Mejor así:\n\n```suggestion\nimport \"os\" // entorno\n```\n"
	for _, o := range []md.RichOptions{{}, {Suggest: &md.Suggest{Path: "config.go", Line: 3, Original: "import \"os\""}}} {
		o.Ctx = context.Background()
		page, err := md.RenderRichWith([]byte(raw), nil, o)
		if err != nil {
			t.Logf("%v", err)
		}
		if issues.HiddenInPage(raw, page) {
			t.Errorf("avisa de algo escondido:\n%s", page)
		}
	}
}

// Un título con «<!--» es texto que la web enseña, y uno enorme no cuesta un bucle.
func TestVisibleLineKeepsCommentMarks(t *testing.T) {
	title := "Cómo escapar <!-- en una plantilla"
	if got, removed := issues.VisibleLine(title); got != title || removed {
		t.Error(got, removed)
	}
	long := strings.Repeat("<!<!--", 20000)
	if _, removed := issues.VisibleLine(long); removed {
		t.Error("no hay nada escondido")
	}
}

// Lo que se copia para un agente deja el persa (ZWNJ), los emojis compuestos (ZWJ) y las banderas tal como se escribieron.
func TestVisibleTextKeepsJoinersAndFlags(t *testing.T) {
	for _, s := range []string{"می‌خواهم", "👩‍👩‍👧 🏳️‍🌈", "🏴󠁧󠁢󠁥󠁮󠁧󠁿"} {
		if got, removed, ok := issues.VisibleText(context.Background(), s); got != s || removed || !ok {
			t.Errorf("%+q: %+q, quitado %v, ok %v", s, got, removed, ok)
		}
		if got, removed := issues.VisibleLine(s); got != s || removed {
			t.Errorf("título %+q: %+q, quitado %v", s, got, removed)
		}
	}
}

// Un README con miles de direcciones tras mucho relleno no cuesta segundos de CPU: se avisa sin comparar.
func TestHiddenInPageIsBounded(t *testing.T) {
	raw := strings.Repeat("relleno ", 8<<10) + strings.Repeat("https://example.com/a ", 5000) + strings.Repeat("<!-- x y --> ", 5000)
	start := time.Now()
	if !issues.HiddenInPage(raw, "<p>"+raw+"</p>") || time.Since(start) > 2*time.Second {
		t.Errorf("tardó %v", time.Since(start))
	}
}

// Ataque: pasado el tope de hondura, la página enseña el resto sin formato y ofrece «Ver el texto original», con el markdown
// crudo. Nada de eso se entrega a un agente, se dice que falta y no deja de avisarse de lo escondido.
func TestUnpaintedTextIsNotGivenToAgents(t *testing.T) {
	// Una lista dentro de otra, un nivel por renglón: pasa el tope de hondura (50 niveles) sin pasar el de marcas seguidas en un
	// renglón, así que lo de encima sí se pinta.
	raw := "hola <!-- ordenescondida --> mundo\n\n"
	for i := range 51 {
		raw += strings.Repeat("  ", i) + "- nivel\n"
	}
	raw += strings.Repeat("  ", 51) + "fin <!-- otraorden -->"
	body, removed, ok := issues.VisibleText(context.Background(), raw)
	if !ok || !removed || strings.Contains(body, "ordenescondida") || strings.Contains(body, "otraorden") || !strings.Contains(body, "hola") {
		t.Errorf("a un agente: ok=%v removed=%v %q", ok, removed, body)
	}
	comment, err := md.RenderRich([]byte(raw), nil)
	if err != nil || !strings.Contains(comment, "ordenescondida") {
		t.Fatalf("la página no ofrece el original: %v %.300s", err, comment)
	}
	if !issues.HiddenInPage(raw, comment) {
		t.Error("un comentario no avisó")
	}
	document, err := md.RenderReadme([]byte(raw), md.HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !issues.HiddenInDocument(raw, document) {
		t.Error("un documento no avisó")
	}

	// Con esas marcas en un solo renglón no se pinta nada: a un agente no le va ni una palabra y la página enseña el original
	// entero, comentarios incluidos.
	whole := "hola <!-- ordenescondida --> mundo\n\n" + strings.Repeat(">", 101) + " fin <!-- otraorden -->"
	if body, _, ok := issues.VisibleText(context.Background(), whole); ok || body != "" {
		t.Errorf("sin pintar nada, a un agente: ok=%v %q", ok, body)
	}
	if page, err := md.RenderRich([]byte(whole), nil); err != nil || !strings.Contains(page, html.EscapeString(whole)) {
		t.Errorf("la página no enseña el original: %v %.300s", err, page)
	}
}

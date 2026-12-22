package md

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"jighub/internal/highlight"
)

// Los ataques que agotaban la memoria o la CPU con poco texto. Cada uno, por cada camino, sale acotado (o como texto), sin
// pedir memoria a lo loco. El resto del catálogo, con procesos aparte, está en hostil_ataque_test.go (etiqueta `ataque`).
func TestAtaquesConocidosSalenAcotados(t *testing.T) {
	attrs := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, " a%d", i)
		}
		return b.String()
	}
	formatting := func() string {
		var b strings.Builder
		for i := range 32 {
			fmt.Fprintf(&b, "<b title=%d>", i)
		}
		return b.String()
	}
	cases := map[string]string{
		"math cierra un svg":          "<div><svg></math><style><p><b" + attrs(60_000) + ">" + strings.Repeat("<p>x", 19_000),
		"autocerrada tras salir":      "<div><svg><p><b" + attrs(60_000) + "/>" + strings.Repeat("<p>x", 19_000),
		"sin style":                   "<div><b" + attrs(60_000) + ">" + strings.Repeat("<p>x", 19_000),
		"título repetido":             "[a]: / '" + strings.Repeat(`"`, 480_000) + "'\n\n" + strings.Repeat("[a] ", 9000),
		"título bajo el tope":         "[a]: / '" + strings.Repeat(`"`, 16_000) + "'\n\n" + strings.Repeat("[a] ", 9999),
		"imagen repetida":             "[a]: /" + strings.Repeat("é", 8000) + "\n\n" + strings.Repeat("![a] ", 9999),
		"formato y párrafos":          formatting() + strings.Repeat("\n\nx", 62_000),
		"atributos de html repetidos": "<html" + attrs(50_000) + ">" + strings.Repeat("<html x>", 19_000),
		"tabla con salto de página":   strings.Repeat("a|", 4000) + "\n-|-\f|" + strings.Repeat("-|", 3998) + "\n" + strings.Repeat("a\n", 12_000),
	}
	paths := map[string]func([]byte) (string, error){
		"Render":       func(b []byte) (string, error) { return Render(context.Background(), b) },
		"RenderReadme": func(b []byte) (string, error) { return RenderReadme(b, HTMLOptions{}) },
		"RenderRich":   func(b []byte) (string, error) { return RenderRich(b, nil) },
		"RenderWith":   func(b []byte) (string, error) { return RenderWith(b, Options{}) },
		"Tokens":       func(b []byte) (string, error) { Tokens(context.Background(), b); return "", nil },
		"Tasks":        func(b []byte) (string, error) { Tasks(context.Background(), b); return "", nil },
	}
	for name, src := range cases {
		for how, f := range paths {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			out, err := f([]byte(src))
			if err != nil {
				t.Fatalf("%s/%s: %v", name, how, err)
			}
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("%s/%s: tardó %s", name, how, d)
			}
			runtime.ReadMemStats(&after)
			if got := after.TotalAlloc - before.TotalAlloc; got > 768<<20 {
				t.Errorf("%s/%s: pidió %d MiB", name, how, got>>20)
			}
			if len(out) > 8*len(src) {
				t.Errorf("%s/%s: %d bytes de salida para %d de entrada", name, how, len(out), len(src))
			}
		}
	}
}

// El HTML escrito a mano sale como su texto: ni etiquetas enseñadas ni interpretadas.
func TestHTMLCrudoSeReduceATexto(t *testing.T) {
	SetImageProxy(testProxy)
	src := "<div align=\"center\">\n  <h1>Mi <b>pro</b>yecto</h1>\n  <!-- nota -->\n  <p>Hola &amp; adiós<br>fin</p>\n  <img src=\"logo.png\" alt=\"Logo\" onerror=\"x()\">\n" +
		"  <script>alert(1)</script><style>p{}</style>\n</div>\n\nEn línea <span style=\"x\">esto</span> <script>alert(2)</script> y `<div>` en código.\n"
	out := render(t, src)
	checkHas(t, out,
		[]string{"Mi proyecto", "Hola &amp; adiós<br>", "fin", `<img src="/e/p/crudo/@3/docs/logo.png" alt="Logo" loading="lazy" decoding="async">`, "En línea esto", "&lt;div&gt;"},
		[]string{"<div", "<h1", "<b>", "&lt;h1", "nota", "alert", "p{}", "onerror", "<span", "omitted"})
}

// Sin hueco, el texto plano llega con ErrBusy: quien lo guarda en una caché sabe que no debe.
func TestSinHuecoSeDistingue(t *testing.T) {
	for range 2 {
		release, ok := renderSlots.Acquire(context.Background())
		if !ok {
			t.Fatal("sin hueco al empezar")
		}
		defer release()
	}
	out, err := RenderReadme([]byte("**hola**"), HTMLOptions{})
	if !errors.Is(err, ErrBusy) || !strings.Contains(out, "**hola**") {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestSalidaCortadaMientrasSeEscribe(t *testing.T) {
	w := newCapped(0)
	if guard(func() {
		for {
			_, _ = w.WriteString(strings.Repeat("x", 1024))
		}
	}) {
		t.Fatal("debía cortarse")
	}
	if w.b.Len() > minOutput {
		t.Fatalf("escribió %d", w.b.Len())
	}
	out := plain([]byte(strings.Repeat("a", maxPlain+10)), PlainNotice, "/e/p/crudo/@1/LEEME.md")
	checkHas(t, out, []string{"Solo se ve el principio.", `<a href="/e/p/crudo/@1/LEEME.md">Ver el archivo completo</a>`}, nil)
	if len(out) > maxPlain+1024 {
		t.Fatalf("sin recortar: %d", len(out))
	}
}

// Un README cuyo código no se pudo colorear por falta de hueco sale pintado, y avisa de que no se guarde (tampoco en el pintor).
func TestReadmeSinColorNoSeGuarda(t *testing.T) {
	old := byLanguage
	defer func() { byLanguage = old }()
	byLanguage = func(string, []byte) highlight.Result {
		return highlight.Result{Lines: []string{"x := 1"}, Plain: true, Busy: true}
	}
	src := []byte("# Hola\n\n```go\nx := 1\n```\n")
	out, err := RenderReadme(src, HTMLOptions{})
	if !errors.Is(err, ErrNoColor) || !errors.Is(err, ErrBusy) || !strings.Contains(out, `<h2 id="u-hola">Hola</h2>`) || !strings.Contains(out, "x := 1") {
		t.Fatalf("%v: %s", err, out)
	}
	if page, err := readmePageHere(src, HTMLOptions{}); err != nil || !page.Degraded() || page.HTML != out {
		t.Fatalf("%v: %+v", err, page)
	}
}

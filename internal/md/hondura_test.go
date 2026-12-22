package md

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// niveles es una lista de n niveles, uno por renglón: cada uno abre dos bloques (la lista y su elemento).
func niveles(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%s- nivel%d\n", strings.Repeat("  ", i), i+1)
	}
	return b.String()
}

type camino struct {
	nombre string
	pinta  func([]byte) (string, error)
}

var caminosDeHondura = []camino{
	{"Render", func(s []byte) (string, error) { return Render(context.Background(), s) }},
	{"RenderWith", func(s []byte) (string, error) { return RenderWith(s, Options{}) }},
	{"RenderRich", func(s []byte) (string, error) { return RenderRich(s, nil) }},
	{"RenderReadme", func(s []byte) (string, error) {
		out, err := RenderReadme(s, HTMLOptions{})
		return CopyButtons(out), err
	}},
}

func TestHonduraEnElTope(t *testing.T) {
	// 100 bloques abiertos entran enteros, escritos renglón a renglón o repetidos en uno solo.
	for _, src := range []string{niveles(maxOpenBlocks / 2), strings.Repeat(strings.Repeat("- ", 50)+"hoja\n", 3), strings.Repeat("> ", 50) + "hoja\n"} {
		for _, c := range caminosDeHondura {
			out, err := c.pinta([]byte(src))
			if err != nil || strings.Contains(out, depthNotice) {
				t.Errorf("%s recortó %.20q: %v", c.nombre, src, err)
			}
		}
	}
}

func TestHonduraSoloElRestoComoTexto(t *testing.T) {
	antes := "**antes**\n\n" + niveles(maxOpenBlocks/2)
	resto := strings.Repeat("  ", 50) + "- hondo <script>alert(1)</script>\n\n**despues** [x](https://a.example) <img src=x onerror=a()>\n\n```go\nx := 1\n```\n"
	for _, c := range caminosDeHondura {
		out, err := c.pinta([]byte(antes + resto))
		if err != nil {
			t.Fatalf("%s: %v", c.nombre, err)
		}
		pintado, texto, hay := strings.Cut(out, depthNotice)
		if !hay || !strings.Contains(pintado, "<strong>antes</strong>") || !strings.Contains(pintado, "nivel50") {
			t.Fatalf("%s: falta lo que sí cabe o el aviso: %.300s", c.nombre, out)
		}
		for _, mal := range []string{"<script", "<img", "<strong", "<a ", "data-copiar", "<li"} {
			if strings.Contains(texto, mal) {
				t.Errorf("%s: el resto salió interpretado o con botón (%s)", c.nombre, mal)
			}
		}
		for _, bien := range []string{"&lt;script&gt;", "**despues**", "```go"} {
			if !strings.Contains(texto, bien) {
				t.Errorf("%s: falta %q en el resto", c.nombre, bien)
			}
		}
	}
}

func TestHonduraDesplegablesYSangria(t *testing.T) {
	var b strings.Builder
	for i := range 12 {
		b.WriteString(strings.Repeat(" ", 100*i) + strings.Repeat("- ", 50) + ":::details x\n")
	}
	b.WriteString(strings.Repeat("\n", 30_000) + "x\n")
	for _, c := range caminosDeHondura {
		out, err := c.pinta([]byte(b.String()))
		if err != nil || !strings.Contains(out, depthNotice) || len(out) > 2*maxPlain {
			t.Errorf("%s no lo cortó: %v, %d bytes", c.nombre, err, len(out))
		}
	}
}

// El aviso dice dónde ver el original: el archivo si se conoce y, si no (un comentario), el texto entero ahí mismo.
func TestHonduraDondeVerElOriginal(t *testing.T) {
	src := []byte("**antes**\n\n" + niveles(maxOpenBlocks/2+1))
	out, err := RenderRich(src, nil)
	_, original, hay := strings.Cut(out, "<details><summary>Ver el texto original</summary>")
	if painted, cut := Painted(out); !cut || strings.Contains(painted, depthNotice) || !strings.Contains(painted, "<strong>antes</strong>") {
		t.Errorf("sin lo no pintado: %v %.300s", cut, painted)
	}
	if err != nil || !hay || !strings.Contains(original, "**antes**") {
		t.Errorf("comentario: %v %.300s", err, out)
	}
	out, err = RenderReadme(src, HTMLOptions{Full: "/o/p/crudo/@1/x.md"})
	if err != nil || strings.Contains(out, "<details") || !strings.Contains(out, `<a href="/o/p/crudo/@1/x.md">Ver el archivo completo</a>`) {
		t.Errorf("archivo: %v %.300s", err, out)
	}
}

// Una fórmula mal escrita o demasiado grande falla igual siempre; solo lo que falló por tiempo se vuelve a intentar.
func TestFormulasSoloElTiempoEsPasajero(t *testing.T) {
	for _, src := range []string{`$\frac{$`, "$" + strings.Repeat("x", maxTex+1) + "$", strings.Repeat("$x$ ", maxFormulas+1)} {
		if _, err := RenderRich([]byte(src), nil); err != nil {
			t.Errorf("%.20q: %v", src, err)
		}
		if page, err := readmePageHere([]byte(src), HTMLOptions{}); err != nil || page.Lasts() != 0 || page.Degraded() {
			t.Errorf("%.20q en un README: %+v %v", src, page.Late, err)
		}
	}
	page, _ := pageOf("x", errLate)
	if page.Lasts() != lateKept || page.Degraded() {
		t.Errorf("por tiempo: %+v", page)
	}
	if out, err := page.result(); out != "x" || !errors.Is(err, errLate) {
		t.Errorf("de vuelta: %q %v", out, err)
	}
}

// Lo que se lee de un texto se lee de lo mismo que se pinta.
func TestHonduraLoQueSeLee(t *testing.T) {
	src := "- [ ] una @ana\n\n" + niveles(maxOpenBlocks/2+1) + "\n- [ ] dos @beto #7\n"
	if n, err := Tasks(context.Background(), []byte(src)); err != nil || n.Total != 1 {
		t.Errorf("casillas: %+v %v", n, err)
	}
	toks, err := Tokens(context.Background(), []byte(src))
	if err != nil || len(toks) != 1 || toks[0].Name != "ana" {
		t.Errorf("menciones: %+v %v", toks, err)
	}
	if out, err := ToggleTask(context.Background(), src, 1); err != nil || out != strings.Replace(src, "[ ]", "[x]", 1) {
		t.Errorf("marcar la primera: %v", err)
	}
	if out, err := Neutralize(context.Background(), src); err != nil || out != strings.Replace(src, "@ana", `\@ana`, 1) {
		t.Errorf("neutralizar: %v", err)
	}
}

func TestFormulasTiempo(t *testing.T) {
	var normales, hostiles strings.Builder
	for i := range 300 {
		fmt.Fprintf(&normales, "$$\\sum_{i=1}^{%d} \\frac{(x_i-\\bar{x})^2}{n-1}$$\n\n", i)
		fmt.Fprintf(&hostiles, "$$\\def\\a{\\sqrt{\\frac{x}{y}}}\\def\\b{\\a\\a\\a\\a\\a\\a\\a\\a}%s %d$$\n\n", strings.Repeat(`\b`, 20), i)
	}
	out, err := RenderRich([]byte(normales.String()), nil)
	if err != nil || strings.Count(out, "<math") != 300 || strings.Contains(out, "formula-fallo") {
		t.Errorf("las 300 normales: %v, %d pintadas", err, strings.Count(out, "<math"))
	}
	// Agotar el tiempo no es un fallo del texto: llega lo pintado, marcado para no guardarlo como definitivo.
	out, err = RenderRich([]byte(hostiles.String()), nil)
	pintadas := strings.Count(out, "<math")
	if !errors.Is(err, errLate) || !errors.Is(err, ErrBusy) || pintadas == 0 || !strings.Contains(out, "formula-fallo") {
		t.Errorf("las hostiles: %v, %d pintadas", err, pintadas)
	}
}

// Un texto de usuario no puede escribir la marca de lo no pintado, que haría pasar por no visto lo que la página sí enseña.
func TestNadieMasEscribeLaMarcaDeLoNoPintado(t *testing.T) {
	src := []byte("<div data-sin-pintar>\n\nvisible\n\n</div>\n\n`<div data-sin-pintar>` en código\n")
	rich, err := RenderRich(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		page func() (string, error)
	}{
		{"comentario", func() (string, error) { return rich, nil }},
		{"README", func() (string, error) { return RenderReadme(src, HTMLOptions{}) }},
		{"README con su HTML", func() (string, error) { p, err := readmeHTMLPage(src, HTMLOptions{}); return p.HTML, err }},
	} {
		out, err := c.page()
		if _, cut := Painted(out); err != nil || cut || !strings.Contains(out, "visible") {
			t.Errorf("%s: %v %.300s", c.name, err, out)
		}
	}
}

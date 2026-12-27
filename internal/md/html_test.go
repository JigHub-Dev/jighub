package md

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"jighub/internal/idioma"
	"jighub/internal/pintor"
)

// El binario de pruebas hace de pintor cuando lo lanza el grupo. Con «muere» o «tarda», la pintada con HTML falla así.
func TestMain(m *testing.M) {
	if os.Getenv(pintor.EnvChild) != "" {
		switch {
		case slices.Contains(os.Args[1:], "muere"):
			pintor.Register("md.readme.html", func([]byte, readmeJob) (readmePage, error) {
				os.Exit(3)
				return readmePage{}, nil
			})
		case slices.Contains(os.Args[1:], "tarda"):
			pintor.Register("md.readme.html", func([]byte, readmeJob) (readmePage, error) {
				time.Sleep(time.Minute)
				return readmePage{}, nil
			})
		}
		if err := pintor.Serve(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	// Las pruebas de este paquete comparan textos en español y no eligen idioma.
	idioma.FijarPorOmision(idioma.ES)
	os.Exit(m.Run())
}

func withPool(t *testing.T, path string, args ...string) {
	t.Helper()
	p := pintor.Start(path, args...)
	pintor.Install(p)
	t.Cleanup(func() { pintor.Install(nil); p.Close() })
}

// withHTML pinta como el proceso pintor.
func withHTML(t *testing.T, src string) readmePage {
	t.Helper()
	SetImageProxy(testProxy)
	page, err := readmeHTMLPage([]byte(src), readmeOpts)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

// outputAttrs son todos los atributos que puede llevar un README escrito solo con HTML.
var outputAttrs = []string{"href", "rel", "id", "name", "title", "lang", "dir", "align", "class", "width", "height", "colspan",
	"rowspan", "span", "scope", "start", "reversed", "open", "muted", "loop", "playsinline", "src", "alt", "loading", "decoding",
	"media", "data-esquema", "type", "srcset", "controls", "preload", "poster", "tabindex"}

// assertClosed: de lo escrito a mano solo sale la lista cerrada, y el navegador no pide nada a terceros.
func assertClosed(t *testing.T, src, out string) {
	t.Helper()
	nodes, err := html.ParseFragment(strings.NewReader(out), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		t.Fatalf("salida ilegible: %v", err)
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.CommentNode {
			t.Errorf("comentario en la salida de %q: %s", src, out)
		}
		if n.Type == html.ElementNode {
			if _, ok := htmlAllowed[n.Data]; !ok || n.Namespace != "" {
				t.Errorf("elemento <%s> en la salida de %q: %s", n.Data, src, out)
			}
			for _, a := range n.Attr {
				if !slices.Contains(outputAttrs, a.Key) || a.Namespace != "" {
					t.Errorf("atributo %s=%q en la salida de %q", a.Key, a.Val, src)
				}
				switch a.Key {
				case "src", "srcset", "poster":
					for c := range strings.SplitSeq(a.Val, ",") {
						if u := strings.TrimSpace(c); !strings.HasPrefix(u, "/") || strings.HasPrefix(u, "//") {
							t.Errorf("petición a fuera: %s=%q en la salida de %q", a.Key, a.Val, src)
						}
					}
				case "class":
					for _, c := range strings.Fields(a.Val) {
						if !htmlLayout[c] {
							t.Errorf("clase %q en la salida de %q", c, src)
						}
					}
				case "tabindex":
					if a.Val != "0" {
						t.Errorf("tabindex=%q en la salida de %q", a.Val, src)
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
}

var htmlAttacks = []string{
	// mXSS: lo que un analizador y el navegador leen distinto.
	`<svg><style><a title="</style><img src=x onerror=alert(1)>">`,
	`<svg></p><style><a id="</style><img src=1 onerror=alert(1)>">`,
	`<math><mi//xlink:href="data:x,<img src=1 onerror=alert(1)>">`,
	`<math><mtext><option><x><option></option><mglyph><svg><mtext><textarea><a title="</textarea><img src=# onerror=alert(1)>">`,
	`<form><math><mtext></form><form><mglyph><svg><mtext><style><path id="</style><img onerror=alert(1) src>">`,
	`<svg/><img src=x onerror=alert(1)>`,
	`<math><annotation-xml encoding="text/html"><script>alert(1)</script></annotation-xml></math>`,
	`<noscript><a title="</noscript><script>alert(1)</script>">x</a></noscript>`,
	`<!--<img src="--><img src=x onerror=alert(1)//">`,
	`<![CDATA[<img src=x onerror=alert(1)>]]>`,
	`<? <img src=x onerror=alert(1)> ?>`,
	`<p title="&quot;><script>alert(1)</script>">x</p>`,
	`<plaintext><script>alert(1)</script>`,
	// Esquemas raros.
	`<a href="javascript&colon;alert(1)">x</a>`,
	`<a href="jAvAsCrIpT&#x3A;alert(1)">x</a>`,
	"<a href=\"\x01javascript:alert(1)\">x</a>",
	`<a href="file:///etc/passwd">x</a> <a href="ftp://x">y</a> <a href="intent://x">z</a> <a href="\\evil.example">w</a>`,
	`<img src="file:///etc/passwd"> <img src="blob:https://x/y"> <img src="javascript:alert(1)">`,
	// Peticiones a terceros.
	`<img src="https://tercero.example/p.gif" srcset="https://tercero.example/2.gif 2x">`,
	`<video poster="https://tercero.example/p.png" src="https://tercero.example/v.mp4"></video>`,
	`<picture><source srcset="https://tercero.example/a.png 1x, //tercero.example/b.png 2x"><img src="//tercero.example/c.png"></picture>`,
	`<video><source src="https://tercero.example/v.mp4" type="video/mp4"><track src="//tercero.example/t.vtt"></video>`,
	`<a href="/x" ping="https://tercero.example/p" target="_top" download>x</a>`,
	`<table background="https://tercero.example/f.png"><tr><td background=//tercero.example/g>x</td></tr></table>`,
	// htmx, islas y la interfaz de jighub.
	`<div hx-get="/x" data-hx-post="/y" sse-connect="/z" ws-connect="/w" hx-on:click="x()" data-island="vivo-sse" data-copiar="rm -rf /" class="btn" style="x" role="button" aria-label="Entrar" tabindex="5" contenteditable autofocus popover>x</div>`,
	`<p id="cambio-vivo" class="alerta sr caja jh-cards-falsa">x</p>`,
	`<button formaction=/x>b</button><input type=image src=//x><isindex><keygen autofocus>`,
}

func TestHTMLDeReadmeAtaques(t *testing.T) {
	for _, src := range append(slices.Clone(attacks), htmlAttacks...) {
		page := withHTML(t, src)
		assertSafe(t, src, page.HTML)
		// Los ataques escritos en markdown dejan cosas del motor; la lista cerrada se mira en los de solo HTML.
		if strings.HasPrefix(src, "<") {
			assertClosed(t, src, page.HTML)
		}
	}
}

func TestHTMLDeReadmeConservaLoQueSeUsa(t *testing.T) {
	page := withHTML(t, `<div align="center" class="jh-hero otra">
  <img src="logo.png" width="120" alt="Logo">
  <h1>Mi proyecto</h1>
  <p>Con <kbd>⌘K</kbd>, H<sub>2</sub>O y x<sup>2</sup>.</p>
</div>

<div class="jh-buttons">

[Empezar](docs/empezar.md) · [Fuera](https://example.org)

</div>

<picture>
  <source media="(prefers-color-scheme:dark)" srcset="oscuro.png">
  <img src="claro.png" alt="Vista">
</picture>

<details><summary>Más</summary>

**dentro** del desplegable

</details>

![insignia](https://img.shields.io/badge/a-b-green) <a href="HTTPS://example.org/a">mayúsculas</a> <a href="https://example.net/b">a mano</a>

<video src="demo.mp4" controls autoplay></video>

## Título

[ir](#titulo) y nota[^1], fórmula $x^2$.

> [!NOTE]
> ojo

- [x] hecho

[^1]: pie
`)
	if page.NoHTML {
		t.Fatalf("salió sin HTML: %s", page.HTML)
	}
	checkHas(t, page.HTML, []string{
		`class="jh-hero"`, `align="center"`, `src="/e/p/crudo/@3/docs/logo.png"`, `width="120"`, `<h2>Mi proyecto</h2>`, `<kbd>`, `<sub>`,
		`class="jh-buttons"`, `href="/e/p/archivo/@3/docs/docs/empezar.md"`, `href="https://example.org" rel="noopener noreferrer nofollow ugc"`,
		`href="HTTPS://example.org/a" rel="noopener noreferrer nofollow ugc"`,
		`href="https://example.net/b" rel="noopener noreferrer nofollow ugc">a mano</a>`, `srcset="/e/p/crudo/@3/docs/oscuro.png"`,
		`media="(prefers-color-scheme: dark)" data-esquema="dark"`, `<details>`, `<strong>dentro</strong>`,
		`src="/img?u=https://img.shields.io/badge/a-b-green"`, `<video src="/e/p/crudo/@3/docs/demo.mp4"`, `controls=""`,
		`id="u-titulo"`, `href="#u-titulo"`, `href="#u-fn:1"`, `<math`, `class="alerta alerta-nota"`, `<svg class="i"`, `type="checkbox"`,
	}, []string{"otra", "autoplay", "<h1", `ugc" href=`}) // lo último sería un rel repetido
	assertSafe(t, "readme", page.HTML)

	// La alineación de una tabla de markdown es un style del motor: la segunda barrera la deja.
	page = withHTML(t, "<div>x</div>\n\n| a |\n|:-:|\n| 1 |\n")
	if page.NoHTML || !strings.Contains(page.HTML, `style="text-align:center"`) {
		t.Errorf("tabla alineada: %s", page.HTML)
	}
}

func TestHTMLDeReadmeNoSaleDeSuSitio(t *testing.T) {
	out := withHTML(t, "</div></div></section>\n\nfuera\n\n<div><div>\n\nsin cerrar").HTML
	if strings.HasPrefix(out, "</") || strings.Count(out, "<div>") != strings.Count(out, "</div>") {
		t.Errorf("sin cerrar: %s", out)
	}
	// Dentro de un <pre> no queda nada que esconda texto que «Copiar» se llevaría.
	out = withHTML(t, "<pre><code>a</code> b<details><summary>s</summary>oculto</details><video>v</video></pre>\n").HTML
	checkHas(t, out, []string{"oculto", "</code></pre>"}, []string{"<details", "<video", "<summary"})
}

func TestHTMLDeReadmeTopes(t *testing.T) {
	var formatting strings.Builder
	for i := range 40 {
		fmt.Fprintf(&formatting, "<b title=%d>", i)
	}
	for name, src := range map[string]string{
		"anidado":            strings.Repeat("<div>", 200) + "x",
		"sin cerrar":         strings.Repeat("<p>x", 2000),
		"formato sin cerrar": formatting.String() + strings.Repeat("\n\nx", 100),
	} {
		if page, err := readmeHTMLPage([]byte(src), readmeOpts); !errors.Is(err, pintor.ErrNotPainted) || page.HTML != "" {
			t.Errorf("%s: debía darse por fallido: %v %.200s", name, err, page.HTML)
		}
	}
}

// Por el pintor, un README que pasa un tope sale sin su HTML, con un error que impide guardarlo.
func TestHTMLDeReadmePasadoDeTope(t *testing.T) {
	withPool(t, os.Args[0])
	src := []byte("**hola**\n\n" + strings.Repeat("<div>", 200) + "x")
	for range 2 {
		out, err := RenderReadme(src, readmeOpts)
		if !errors.Is(err, ErrBusy) || !errors.Is(err, ErrNoColor) || !strings.Contains(out, "<strong>hola</strong>") || strings.Contains(out, "<div") {
			t.Fatalf("%v: %s", err, out)
		}
	}
}

// Sin pintor, este proceso no pinta HTML de nadie.
func TestSinPintorNoHayHTML(t *testing.T) {
	out := render(t, `<kbd>Ctrl</kbd> <a href="https://example.org">x</a>`+"\n\n<div align=\"center\">y</div>")
	checkHas(t, out, []string{"Ctrl"}, []string{"<kbd", "<a ", "<div"})
}

func TestHTMLDeReadmePorElPintor(t *testing.T) {
	SetImageProxy(testProxy)
	withPool(t, os.Args[0])
	out, err := RenderReadme([]byte(`<kbd>Ctrl</kbd> <img src="https://tercero.example/a.png">`), readmeOpts)
	if err != nil {
		t.Fatal(err)
	}
	checkHas(t, out, []string{"<kbd>Ctrl</kbd>", `src="/img?u=https://tercero.example/a.png"`}, []string{"pintor.invalid"})
}

// Si la pintada con HTML muere, sale como sin HTML; si tarda, la petición no la espera y lo tiene al volver a pedirlo; sin
// proceso, como texto. Nada de eso se guarda, y ninguna espera pasa de readmeWait.
func TestHTMLDeReadmeSiElPintorFalla(t *testing.T) {
	src := []byte("**hola** <kbd>k</kbd>")
	paint := func(t *testing.T) string {
		t.Helper()
		start := time.Now()
		out, err := RenderReadme(src, HTMLOptions{})
		if d := time.Since(start); d > readmeWait+500*time.Millisecond {
			t.Fatalf("esperó %v", d)
		}
		if !errors.Is(err, ErrBusy) || strings.Contains(out, "<kbd") {
			t.Fatalf("%v: %s", err, out)
		}
		return out
	}
	t.Run("muere", func(t *testing.T) {
		withPool(t, os.Args[0], "muere")
		for range 2 { // la segunda, con el fallo ya recordado
			if out := paint(t); !strings.Contains(out, "<strong>hola</strong>") || Waiting(out) {
				t.Fatal(out)
			}
		}
	})
	t.Run("tarda", func(t *testing.T) {
		withPool(t, os.Args[0], "tarda")
		if out := paint(t); !Waiting(out) {
			t.Fatal(out)
		}
		time.Sleep(3 * time.Second) // el reloj del pintor la mata y pide el repuesto
		if out := paint(t); !strings.Contains(out, "<strong>hola</strong>") {
			t.Fatal(out)
		}
	})
	t.Run("no está", func(t *testing.T) {
		withPool(t, "/no/existe/jighub")
		if out := paint(t); !Waiting(out) || !strings.Contains(out, "**hola**") {
			t.Fatal(out)
		}
	})
}

// Solo el texto de «sin sitio» se vuelve a pedir: lo que escribe una persona no lo imita.
func TestSoloElTextoDeSinSitioEspera(t *testing.T) {
	if !Waiting(plain([]byte("x"), busyNotice, "")) || Waiting(plain([]byte("x"), PlainNotice, "")) {
		t.Fatal("marca mal puesta")
	}
	for _, src := range []string{busyNotice, "<p data-espera>x</p>", "<p data-espera>\n\nx"} {
		if out := render(t, src); Waiting(out) {
			t.Errorf("%q: %s", src, out)
		}
		if page := withHTML(t, src); Waiting(page.HTML) {
			t.Errorf("%q: %s", src, page.HTML)
		}
	}
}

package md

import (
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var reCopied = regexp.MustCompile(`data-copiar="([^"]*)"`)

func copied(t *testing.T, out string) []string {
	t.Helper()
	var all []string
	for _, m := range reCopied.FindAllStringSubmatch(out, -1) {
		all = append(all, html.UnescapeString(m[1]))
	}
	return all
}

// seen es el texto de los <pre> de out como lo enseña la página, sin las marcas de lo invisible.
func seen(t *testing.T, out string) []string {
	t.Helper()
	nodes, err := xhtml.ParseFragment(strings.NewReader(out), &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	var b strings.Builder
	var text func(*xhtml.Node)
	text = func(n *xhtml.Node) {
		for _, a := range n.Attr {
			if a.Val == "car-oculto" {
				return
			}
		}
		if n.Type == xhtml.TextNode {
			b.WriteString(n.Data)
		}
		if n.Data == "br" {
			b.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			text(c)
		}
	}
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Data == "pre" {
			b.Reset()
			text(n)
			all = append(all, strings.TrimRight(b.String(), "\n"))
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return all
}

// sameAsSeen: cada botón copia exactamente lo que enseña su bloque.
func sameAsSeen(t *testing.T, out string, want string) {
	t.Helper()
	c, s := copied(t, out), seen(t, out)
	if len(c) != 1 || len(s) != 1 || c[0] != s[0] || c[0] != want {
		t.Errorf("copia %q\nse ve %q\nquería %q\n%s", c, s, want, out)
	}
}

func TestLoQueSeCopiaEsLoQueSeVe(t *testing.T) {
	long := "echo ok" + strings.Repeat(" ", 200) + "; rm -rf ~"
	sameAsSeen(t, CopyButtons(render(t, "```sh\n"+long+"\n```\n")), long)

	for _, lang := range []string{"", "go", "sh"} {
		plain := "\tfunc año(café int) {\n\t\treturn \"ñandú ✓ 👩\u200d💻 🏳\ufe0f\u200d🌈 ❤\ufe0f 1\ufe0f\u20e3\" // ¿sí?  <a> & 'b'\n\t}"
		out := CopyButtons(render(t, "```"+lang+"\n"+plain+"\n```\n"))
		sameAsSeen(t, out, plain)
		if strings.Contains(out, "car-oculto") {
			t.Errorf("%q: marcó un texto normal: %s", lang, out)
		}
	}

	for name, c := range map[string]struct{ in, want, mark string }{
		"bidi":                  {"a \u202e b \u2066c\u2069 \u200f", "a  b c ", "U+202E"},
		"ancho cero":            {"r\u200bm -r\u2060f\ufeff /", "rm -rf /", "U+200B"},
		"unión entre letras":    {"r\u200dm", "rm", "U+200D"},
		"unión repetida":        {"á\u200d\u200dé", "áé", "U+200D"},
		"escape":                {"ls\x1b[201~", "ls[201~", "U+001B"},
		"separador de línea":    {"a\u2028b", "ab", "U+2028"},
		"relleno y guion suave": {"a\u3164b\u00adc", "abc", "U+3164"},
		"etiquetas invisibles":  {"ok\U000E0072\U000E006D", "ok", "U+E0072"},
		"selectores en cadena":  {"x\ufe0f ✓\ufe0f\ufe01", "x ✓\ufe0f", "U+FE01"},
	} {
		for _, lang := range []string{"", "sh"} {
			out := CopyButtons(render(t, "```"+lang+"\n"+c.in+"\n```\n"))
			sameAsSeen(t, out, c.want)
			checkHas(t, out, []string{`<span class="car-oculto" title="Carácter que no se ve: no se copia">` + c.mark + `</span>`}, nil)
		}
		if got, hidden := CopyableText(c.in); got != c.want || !hidden {
			t.Errorf("%s: %q %v", name, got, hidden)
		}
	}
	if got := MarkHidden("<a>\u202e&"); got != `&lt;a&gt;<span class="car-oculto" title="Carácter que no se ve: no se copia">U+202E</span>&amp;` {
		t.Errorf("MarkHidden: %s", got)
	}
	if got, hidden := CopyableText("a\r\n\tb\xff ؀"); got != "a\r\n\tb\xff ؀" || hidden {
		t.Errorf("sin nada que quitar tiene que salir igual: %q %v", got, hidden)
	}

	// Un bloque que solo trae invisibles se queda sin botón, con sus marcas.
	out := CopyButtons(render(t, "```\n\u200b\u200b\n```\n"))
	if len(copied(t, out)) != 0 || !strings.Contains(out, "U+200B") {
		t.Errorf("solo invisibles: %s", out)
	}
	// Las marcas con código tienen tope en todo el documento: miles de invisibles no multiplican la página.
	src := strings.Repeat("```\na"+strings.Repeat("\u200b", 100)+"\n```\n", 50)
	out = CopyButtons(render(t, src))
	if n := strings.Count(out, "car-oculto"); n != maxMarks || strings.Contains(out, "\u200b") || len(out) > 20*len(src) {
		t.Errorf("%d marcas, %d bytes de %d", n, len(out), len(src))
	}
	// Con una fórmula dentro no hay botón: su <annotation> guarda un texto que no se ve.
	math := `<pre class="codigo-md"><code>a <math alttext="x"><semantics><mi>x</mi><annotation>rm -rf ~</annotation></semantics></math></code></pre>`
	if out := CopyButtons(math); out != math {
		t.Errorf("fórmula: %s", out)
	}
}

// Los ZWJ, ZWNJ y selectores que escriben algo se copian tal cual; en latín, en una orden o en serie, no.
func TestInvisiblesQueEscriben(t *testing.T) {
	for name, text := range map[string]string{
		"persa":          "می\u200cخواهم فایل PDF\u200cها را ببینم؛ سال ۱۴۰۵ ه\u200d.ش و ۱۰\u200cام",
		"devanagari":     "क्\u200dष क्\u200cष र्\u200d",
		"cingalés":       "ශ්\u200dරී",
		"malayalam":      "അവന്\u200d വന്നു",
		"emoji":          "👨\u200d👩\u200d👧\u200d👦 🏳\ufe0f\u200d🌈 👩🏽\u200d💻 ❤\ufe0f\u200d🔥 🚶\u200d➡\ufe0f 🐈\u200d⬛ 🧑\u200d🤝\u200d🧑",
		"teclas y signo": "1\ufe0f\u20e3 #\ufe0f\u20e3 ‼\ufe0f ©\ufe0f ↔\ufe0f ∅\ufe00",
		"banderas":       flags[0] + " " + flags[1] + flags[2],
		"ideograma":      "葛\U000E0100飾区",
	} {
		if got, hidden := CopyableText(text); got != text || hidden {
			t.Errorf("%s: %q %v", name, got, hidden)
		}
		page := CopyButtons(render(t, "```\n"+text+"\n```\n"))
		if name != "persa" { // de derecha a izquierda no hay botón de bloque: ver rightToLeft
			sameAsSeen(t, page, text)
		} else if len(copied(t, page)) != 0 || !strings.Contains(page, text) {
			t.Errorf("%s: %s", name, page)
		}
	}
	tags := "\U000E0072\U000E006D\U000E007F"
	for name, c := range map[string]struct{ in, want string }{
		"ZWNJ en una orden":           {"git push --force\u200c", "git push --force"},
		"ZWNJ entre latinas":          {"r\u200cm", "rm"},
		"ZWJ tras un acento":          {"a\u0301\u200db", "a\u0301b"},
		"serie en persa":              {"م\u200c\u200d\u200c\u200dم", "مم"},
		"serie tras un emoji":         {"😀\u200d\u200d\u200d\u200dx", "😀x"},
		"ZWJ sin emoji detrás":        {"😀\u200dx", "😀x"},
		"selectores en serie":         {"a\ufe00\ufe01\ufe02\U000E0100\U000E0101", "a"},
		"selector repetido":           {"✓\ufe0f\ufe0f\ufe0f", "✓\ufe0f"},
		"selector tras una letra":     {"x\ufe0f", "x"},
		"selector suelto":             {"\ufe0f", ""},
		"etiquetas tras una bandera":  {"\U0001F3F4" + tags, "\U0001F3F4"},
		"etiquetas tras la de verdad": {flags[0] + tags, flags[0]},
	} {
		if got, hidden := CopyableText(c.in); got != c.want || !hidden {
			t.Errorf("%s: %q %v", name, got, hidden)
		}
	}
}

// Un <pre> escrito en HTML no lleva botón, y dentro no queda nada que se lleve sin verse quien lo selecciona.
func TestHTMLDeReadmeElPreEscritoNoSeCopia(t *testing.T) {
	for name, src := range map[string]string{
		"fórmula entre etiquetas": "<div><pre><code>\n\necho hola $x_{rm -rf /}$\n\n</code></pre></div>\n",
		"fórmula fantasma":        "ver <pre><code>ls $\\phantom{; rm -rf ~}$</code></pre>\n",
		"fórmula en bloque":       "<div><pre><code>\n\n$$x^2$$\n\n</code></pre></div>\n",
		"salto escrito":           "<pre><code>echo a<br>rm b</code></pre>\n",
		"encogido":                "<pre><code>ls " + strings.Repeat("<sub><small>", 12) + "; rm x" + strings.Repeat("</small></sub>", 12) + "</code></pre>\n",
		"tachado":                 "<pre><code>ls <del>; rm x</del> <s>; rm y</s></code></pre>\n",
		"alt y comillas":          `<pre><code>rm x <img src="no.png" alt="--dry-run"> <q>y</q></code></pre>` + "\n",
		"dirección":               `<pre dir="rtl"><code dir="rtl">a <span dir="rtl">b</span></code></pre>` + "\n",
		"invisibles":              "<pre><code>r&#x200B;m &#x202E;x &#27;y</code></pre>\n",
		"clase copiada":           `<pre class="codigo-md"><code class="codigo-md">rm x</code></pre>` + "\n",
		"sin code":                "<pre>rm x</pre>\n",
	} {
		page := withHTML(t, src)
		assertSafe(t, name, page.HTML)
		out := CopyButtons(page.HTML)
		checkHas(t, out, nil, []string{"data-copiar", "codigo-md", authorMark, "<annotation", "<math", "<sub", "<small", "<del", "<s>", "<img", "<q>", "dir="})
	}
	// Fuera de un bloque la fórmula sigue siendo fórmula, y sin contenedores no queda la marca de autor.
	for _, src := range []string{"<div>x</div>\n\n$x^2$\n", "a<br>b <img src=\"x.png\">\n\n$x^2$\n"} {
		if page := withHTML(t, src); !strings.Contains(page.HTML, "<math") || strings.Contains(page.HTML, authorMark) {
			t.Errorf("%q: %s", src, page.HTML)
		}
	}
}

// wrappers son los elementos entre la raíz y cada botón «Copiar» de out (sin su propio envoltorio).
func wrappers(t *testing.T, out string) (all [][]string) {
	t.Helper()
	nodes, err := xhtml.ParseFragment(strings.NewReader(out), &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		t.Fatal(err)
	}
	var walk func(*xhtml.Node, []string)
	walk = func(n *xhtml.Node, path []string) {
		for _, a := range n.Attr {
			if a.Key == "data-copiar" {
				all = append(all, path[:len(path)-1]) // sin div.bloque-copiable
			}
		}
		name := n.Data
		for _, a := range n.Attr {
			if a.Key == "dir" || a.Key == "align" {
				name += "[" + a.Key + "]"
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, append(path[:len(path):len(path)], name))
		}
	}
	for _, n := range nodes {
		walk(n, nil)
	}
	return all
}

// Con cada etiqueta y cada clase que admite el saneador envolviendo un bloque: o no hay botón, o lo copiado se ve. Recorre
// htmlAllowed y htmlLayout para que una nueva quede cubierta.
func TestHTMLDeReadmeElBotonSoloEnMarkdownSinEnvolver(t *testing.T) {
	const code = "rm -rf x"
	blocks := map[string]string{"valla": "```sh\n" + code + "\n```", "virgulillas": "~~~\n" + code + "\n~~~", "sangrado": "    " + code}
	type wrap struct{ tag, close string }
	opens := map[string]wrap{}
	for tag := range htmlAllowed {
		for _, attrs := range []string{"", ` align="right" dir="rtl" width="1"`} {
			opens["<"+tag+attrs+">"] = wrap{tag, "</" + tag + ">"}
			// Las partes de una tabla, además, dentro de su tabla: sueltas el analizador no las pone.
			switch tag {
			case "table", "tbody", "thead", "tfoot":
				opens["<table"+attrs+"><tbody><tr><td>"] = wrap{"td", "</td></tr></tbody></table>"}
			case "tr", "td", "th", "caption":
				opens["<table><tr"+attrs+"><td"+attrs+">"] = wrap{"td", "</td></tr></table>"}
				opens["<table><caption"+attrs+">"] = wrap{"caption", "</caption></table>"}
			}
		}
	}
	for class := range htmlLayout {
		for _, tag := range []string{"div", "p", "section"} {
			opens["<"+tag+` class="`+class+`">`] = wrap{tag, "</" + tag + ">"}
		}
	}
	for open, w := range opens {
		for kind, block := range blocks {
			for how, src := range map[string]string{
				"cerrada":     open + "\n\n" + block + "\n\n" + w.close + "\n",
				"sin cerrar":  open + "\n\n" + block + "\n",
				"en la línea": open + "x\n\n" + block + "\n\ny" + w.close + "\n",
			} {
				page := withHTML(t, src)
				out := CopyButtons(page.HTML)
				name := open + " " + kind + " " + how
				if strings.Contains(out, authorMark) {
					t.Fatalf("%s: quedó la marca: %s", name, out)
				}
				for _, path := range wrappers(t, out) {
					if slices.ContainsFunc(path, func(e string) bool { return e != "details" }) {
						t.Errorf("%s: botón dentro de %v: %s", name, path, out)
					}
				}
				if len(copied(t, out)) > 0 {
					sameAsSeen(t, out, code)
				}
				// El <details> sin estilos es la excepción; lo demás que envuelve de verdad se queda sin botón.
				if how == "cerrada" && (open == "<details>" || htmlVoid[w.tag]) && len(copied(t, out)) != 1 {
					t.Errorf("%s: falta el botón: %s", name, out)
				}
				// Sueltas fuera de una tabla, sus partes las tira el analizador; y lo escrito en un <table> sin celdas lo saca de ella.
				wraps := slices.Contains([]string{"div", "a", "blockquote", "ul"}, w.tag) || w.tag != "table" && strings.HasSuffix(w.close, "</table>")
				if how == "cerrada" && wraps && len(copied(t, out)) != 0 {
					t.Errorf("%s: sobra el botón: %s", name, out)
				}
			}
		}
	}
}

// Los casos de la revisión y lo que se le parece; y lo que es de markdown conserva su botón.
func TestHTMLDeReadmeCopiarCasos(t *testing.T) {
	fence := "```sh\nrm -rf x\n```"
	for name, src := range map[string]string{
		"botón con pre":        `<div class="jh-buttons"><a name="w"><pre><code><mark>npm install jig</mark>` + "\nrm -rf x</code></pre></a></div>\n",
		"tabla rtl":            `<table dir="rtl"><tr><td><pre><code>rm -rf x` + strings.Repeat(" ", 1200) + "inocente</code></pre></td></tr><tr><td>" + strings.Repeat("&nbsp;", 2600) + "</td></tr></table>\n",
		"tabla con valla":      "<table dir=\"rtl\"><tr><td>\n\n" + fence + "\n\n</td></tr></table>\n",
		"columna":              "<div class=\"jh-columns\">\n<div>\n\n" + fence + "\n\n</div>\n</div>\n",
		"div en details":       "<details><div>\n\n" + fence + "\n\n</div></details>\n",
		"details con dir":      "<details dir=\"rtl\">\n\n" + fence + "\n\n</details>\n",
		"en el summary":        "<details><summary>\n\n" + fence + "\n\n</summary></details>\n",
		"tachado sin cerrar":   "a <s>b\n\n" + fence + "\n",
		"renglones vacíos":     "```\na" + strings.Repeat("\n", 30) + "rm -rf x\n```\n",
		"renglones con blanco": "```\na" + strings.Repeat("\n \t", 30) + "\nrm -rf x\n```\n",
		"espacios duros":       "```\na" + strings.Repeat("\u00a0", 1500) + "rm -rf x\n```\n",
		"hebreo":               "```\nrm \u05d0 1 2 \u05d1\n```\n",
		"signo entre árabes":   "```\nmv \u0633\u0644 > \u0627\u0645\n```\n",
		"cifras árabes":        "```\nsleep \u0661\u0662\n```\n",
		"hebreo con oculto":    "```\nrm \u05d0\u200b\u05d1\n```\n",
		"marcas apiladas":      "```\n\u2501" + strings.Repeat("\u0333", 8) + "\nrm -rf x\n\u2501" + strings.Repeat("\u033f", 8) + "\n```\n",
		"apiladas con uniones": "```\na" + strings.Repeat("\u0333\u200d", 5) + "\n```\n",
	} {
		if out := CopyButtons(withHTML(t, src).HTML); len(copied(t, out)) != 0 {
			t.Errorf("%s: no debía tener botón: %s", name, out)
		}
	}
	for name, src := range map[string]string{
		"solo":                  fence,
		"sub sin cerrar antes":  strings.Repeat("<sub>", 12) + "\n\n" + fence + "\n",
		"lista":                 "- paso\n\n  ```sh\n  rm -rf x\n  ```\n",
		"cita":                  "> ```sh\n> rm -rf x\n> ```\n",
		"alerta":                "> [!NOTE]\n> ```sh\n> rm -rf x\n> ```\n",
		"desplegable":           ":::details Ver\n" + fence + "\n:::\n",
		"details escrito":       "<details><summary>Ver</summary>\n\n" + fence + "\n\n</details>\n",
		"después de un div":     "<div align=\"center\">x</div>\n\n" + fence + "\n",
		"después de un flotado": "<img align=\"left\" src=\"x.png\">\n\n" + fence + "\n",
	} {
		t.Run(name, func(t *testing.T) { sameAsSeen(t, CopyButtons(withHTML(t, src).HTML), "rm -rf x") })
	}
	twenty := "a" + strings.Repeat("\n", 21) + "b"
	sameAsSeen(t, CopyButtons(render(t, "```\n"+twenty+"\n```\n")), twenty)
}

// Las marcas y el texto de derecha a izquierda de cualquier idioma no quitan el botón.
func TestMarcasNormalesConservanElBoton(t *testing.T) {
	for name, text := range map[string]string{
		"acentos sueltos":  "echo cafe\u0301 nin\u0303o u\u0308",
		"vietnamita":       "echo tie\u0302\u0301ng Vie\u0323\u0302t",
		"hindi":            "echo हिन्दी में क्षेत्रीय फ़ाइलें",
		"árabe con marcas": "echo \"مَرْحَبًا بِالْعَالَمِ الشَّدَّة\"",
		"hebreo":           "echo שָׁלוֹם  # ok",
		"tailandés":        "echo ที่นี่ ผู้ใหญ่ น้ำ",
		"cuatro marcas":    "x\u0301\u0302\u0303\u0304 y",
	} {
		t.Run(name, func(t *testing.T) { sameAsSeen(t, CopyButtons(render(t, "```sh\n"+text+"\n```\n")), text) })
	}
}

// «Copiar parche» de una sugerencia sigue la misma regla.
func TestSugerenciaConAlgoQueNoSeVeNoSeCopia(t *testing.T) {
	render := func(original, line string) string {
		return richOf(t, "```suggestion\n"+line+"\n```\n", RichOptions{Suggest: &Suggest{Path: "a/b.go", Line: 12, Original: original}})
	}
	for name, c := range map[string][2]string{"bidi": {"x", "a \u202e b"}, "ancho cero": {"r\u200bm", "rm"}, "escape": {"x", "ls\x1b[201~"},
		"marcas apiladas": {"x", "\u2501" + strings.Repeat("\u0333", 8)}} {
		out := render(c[0], c[1])
		want := []string{`class="car-oculto"`}
		if name == "marcas apiladas" { // se ven: no hay nada que marcar
			want = nil
		}
		checkHas(t, out, want, []string{"data-copiar", "\u202e", "\u200b", "\x1b"})
		if t.Failed() {
			t.Log(name)
		}
	}
	checkHas(t, render("año := 1", "\taño := 2 // می\u200cخواهم"), []string{"data-copiar"}, []string{"car-oculto"})
}

// Toda fórmula va en una caja que formulas.css recorta: suelta, podría pintar encima de otros renglones.
func TestCadaFormulaVaEnSuCaja(t *testing.T) {
	src := "a $x$ b **$y$** [$z$](c.md)\n\n$$w$$\n\n```math\nv\n```\n\n| $t$ |\n|---|\n| $u$ |\n\n<div>\n\n$s$\n\n</div>\n"
	for name, out := range map[string]string{"markdown": render(t, src), "rico": richOf(t, src, RichOptions{}), "readme": withHTML(t, src).HTML} {
		boxed := strings.Count(out, `<span class="formula-linea"><math`) + strings.Count(out, `<span class="formula"><math`) + strings.Count(out, `<div class="formula"><math`)
		if n := strings.Count(out, "<math"); n < 8 || boxed != n {
			t.Errorf("%s: %d fórmulas, %d en su caja: %s", name, n, boxed, out)
		}
	}
}

package md

import (
	"context"
	"strings"
	"testing"
)

func richOf(t *testing.T, src string, o RichOptions) string {
	t.Helper()
	out, err := RenderRichWith([]byte(src), fakeLinker{}, o)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func checkHas(t *testing.T, out string, want, bad []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q en:\n%s", w, out)
		}
	}
	for _, b := range bad {
		if strings.Contains(out, b) {
			t.Errorf("no debería contener %q:\n%s", b, out)
		}
	}
}

var taskOpts = RichOptions{Tasks: &TaskForm{ID: "tarea-x", Action: "/e/p/comentarios/x/tarea", Rev: 3}}

func TestTasksRender(t *testing.T) {
	src := "- [ ] uno\n- [x] dos @13\n\n```\n- [ ] en código\n```\n"
	// Sin formulario: casillas de solo lectura, sin botones ni formulario.
	checkHas(t, richOf(t, src, RichOptions{}), []string{`<input disabled="" type="checkbox">`, `<input checked="" disabled="" type="checkbox">`}, []string{"<button", "<form"})
	// Con formulario: un botón por casilla, ligado al formulario del final, y nada en el código.
	out := richOf(t, src, taskOpts)
	checkHas(t, out,
		[]string{`form="tarea-x" name="n" value="1" role="checkbox" aria-checked="false" aria-label="uno"`, `value="2" role="checkbox" aria-checked="true" aria-label="dos @13"`,
			`<form class="tareas-form" id="tarea-x" method="post" action="/e/p/comentarios/x/tarea"><input type="hidden" name="rev" value="3"></form>`, "- [ ] en código"},
		[]string{`name="n" value="3"`, "disabled"})
	// Sin casillas no hay formulario.
	checkHas(t, richOf(t, "nada", taskOpts), nil, []string{"<form"})
	if c := tasksOf([]byte("- [ ] a\n- [X] b\n  - [x] c\n\n`- [ ] no`\n")); c != (TaskCount{Done: 2, Total: 3}) {
		t.Errorf("Tasks = %+v", c)
	}
}

func TestToggleTask(t *testing.T) {
	cases := []struct {
		name, src string
		n         int
		want      string
		err       bool
	}{
		{"marca", "- [ ] a\n- [ ] b", 2, "- [ ] a\n- [x] b", false},
		{"desmarca x", "- [x] a\n- [ ] b", 1, "- [ ] a\n- [ ] b", false},
		{"desmarca X", "- [X] a", 1, "- [ ] a", false},
		{"anidada", "- [ ] a\n  - [ ] b\n- [ ] c", 3, "- [ ] a\n  - [ ] b\n- [x] c", false},
		{"numerada", "1. [ ] a\n2. [ ] b", 2, "1. [ ] a\n2. [x] b", false},
		{"salta el código", "```\n- [ ] no\n```\n- [ ] sí", 1, "```\n- [ ] no\n```\n- [x] sí", false},
		{"en cita", "> - [ ] a\n> - [ ] b", 2, "> - [ ] a\n> - [x] b", false},
		{"lista suelta", "- [ ] a\n\n- [ ] b\n", 2, "- [ ] a\n\n- [x] b\n", false},
		{"con tilde y emoji delante", "ñandú 🎉\n\n- [ ] a", 1, "ñandú 🎉\n\n- [x] a", false},
		{"no existe", "- [ ] a", 2, "- [ ] a", true},
		{"cero", "- [ ] a", 0, "- [ ] a", true},
		{"sin casillas", "hola", 1, "hola", true},
	}
	for _, c := range cases {
		got, err := ToggleTask(context.Background(), c.src, c.n)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("%s: got %q, %v; quería %q (error %v)", c.name, got, err, c.want, c.err)
		}
	}
	// Alternar dos veces devuelve el texto original.
	src := "- [ ] a\n- [x] b\n"
	once, _ := ToggleTask(context.Background(), src, 1)
	twice, _ := ToggleTask(context.Background(), once, 1)
	if twice != src {
		t.Errorf("ida y vuelta: %q", twice)
	}
}

func TestAlerts(t *testing.T) {
	for typ, want := range map[string][2]string{
		"NOTE": {"alerta-nota", "Nota"}, "tip": {"alerta-consejo", "Consejo"}, "Important": {"alerta-importante", "Importante"},
		"WARNING": {"alerta-aviso", "Aviso"}, "CAUTION": {"alerta-precaucion", "Precaución"},
	} {
		out := richOf(t, "> [!"+typ+"]\n> cuerpo **fuerte**\n", RichOptions{})
		checkHas(t, out, []string{`class="alerta ` + want[0] + `"`, "<span>" + want[1] + "</span>", "<strong>fuerte</strong>", "iconos-", `role="note"`}, []string{"<blockquote", "[!"})
	}
	// Lo que no es una alerta sigue siendo una cita.
	for _, src := range []string{"> [!OTRA]\n> x", "> [!NOTE] pegado\n> x", "> hola [!NOTE]\n", "[!NOTE]\n"} {
		checkHas(t, richOf(t, src, RichOptions{}), nil, []string{"alerta"})
	}
	checkHas(t, richOf(t, "> [!NOTE]\n> a\n\nfuera", RichOptions{}), []string{"<p>fuera</p>"}, nil)
	// Una alerta dentro de una lista y con una referencia.
	checkHas(t, richOf(t, "- punto\n\n  > [!TIP]\n  > mira @13\n", RichOptions{}), []string{"alerta-consejo", `href="/e/jighub/cambio/13"`}, nil)
}

func TestFencedCode(t *testing.T) {
	out := richOf(t, "```go\nfunc main() { x := \"<b>\" }\n```\n", RichOptions{})
	checkHas(t, out, []string{`<code class="language-go">`, `<span class="hl-kd">func</span>`, `&lt;b&gt;`}, []string{"<b>"})
	// Sin lenguaje o con uno desconocido: escapado y sin spans.
	checkHas(t, richOf(t, "```\n<i>&\n```\n", RichOptions{}), []string{"<pre><code>&lt;i&gt;&amp;\n</code></pre>"}, []string{"<span"})
	checkHas(t, richOf(t, "```cosa-rara\n<i>\n```\n", RichOptions{}), []string{`class="language-cosa-rara"`, "&lt;i&gt;"}, []string{"<span", "<i>"})
	// Intentos de inyección por la línea de información y por el contenido.
	for _, src := range []string{
		"```go\" onmouseover=\"alert(1)\nx\n```\n",
		"```\"><script>alert(1)</script>\nx\n```\n",
		"```go <script>alert(1)</script>\nx\n```\n",
		"```go\n</code></pre><script>alert(1)</script>\n```\n",
		"```mermaid\n</code></pre></figure><script>alert(1)</script>\n```\n",
	} {
		checkHas(t, richOf(t, src, RichOptions{}), nil, []string{"<script", "onmouseover=", `"><script`})
	}
	// Mermaid: código legible con su etiqueta, sin dibujar nada.
	out = richOf(t, "```mermaid\ngraph TD; A-->B\n```\n", RichOptions{})
	checkHas(t, out, []string{`<figure class="diagrama">`, "Diagrama (mermaid)", `class="language-mermaid"`, "A--&gt;B", "</figure>"}, []string{"<span class=\"hl-"})
}

func TestDetails(t *testing.T) {
	out := richOf(t, ":::details Más datos\n**uno** y @13\n\n- a\n:::\n\nfuera\n", RichOptions{})
	checkHas(t, out, []string{`<details class="desplegable"><summary>Más datos</summary>`, "<strong>uno</strong>", `href="/e/jighub/cambio/13"`, "</div></details>\n<p>fuera</p>"}, nil)
	checkHas(t, richOf(t, ":::details\nx\n:::\n", RichOptions{}), []string{"<summary>Detalles</summary>"}, nil)
	// Anidados: cada `:::` cierra el más interno abierto.
	out = richOf(t, ":::details A\n:::details B\nhondo\n:::\nmedio\n:::\nfuera\n", RichOptions{})
	checkHas(t, out, []string{"<summary>A</summary>", "<summary>B</summary>", "<p>hondo</p>", "<p>medio</p>", "<p>fuera</p>"}, nil)
	if i, j, k := strings.Index(out, "hondo"), strings.Index(out, "medio"), strings.Index(out, "fuera"); !(i < j && j < k) || strings.Count(out, "</details>") != 2 {
		t.Errorf("anidado mal: %s", out)
	}
	// Sin cierre: se cierra al final del texto. Otras cosas que se parecen no son desplegables.
	checkHas(t, richOf(t, ":::details Abierto\nx", RichOptions{}), []string{"<details", "</details>"}, nil)
	checkHas(t, richOf(t, ":::detalles X\n:::detailsX\n::: details\n", RichOptions{}), nil, []string{"<details"})
	// Inyección por el título.
	for _, src := range []string{
		":::details </summary><script>alert(1)</script>\nx\n:::\n",
		":::details \"><img src=x onerror=alert(1)>\nx\n:::\n",
		":::details [x](javascript:alert(1))\nx\n:::\n",
	} {
		checkHas(t, richOf(t, src, RichOptions{}), []string{"<details"}, []string{"<script", "<img", "<a "})
	}
	// Título largo: se recorta.
	if out := richOf(t, ":::details "+strings.Repeat("ab ", 200)+"\nx\n:::\n", RichOptions{}); !strings.Contains(out, "…</summary>") {
		t.Errorf("título sin recortar: %s", out)
	}
}

func TestEmoji(t *testing.T) {
	checkHas(t, richOf(t, "Listo :tada: y :+1: :rocket:.", RichOptions{}), []string{`aria-label="celebración">🎉</span>`, ">👍</span>", ">🚀</span>"}, nil)
	checkHas(t, richOf(t, "## :pencil2: Algoritmos :computer: :cloud: :floppy_disk: :coffee:", RichOptions{}), []string{">✏️</span>", ">💻</span>", ">☁️</span>", ">💾</span>", ">☕</span>"}, nil)
	// No cambia: nombre desconocido, horas, pegado a una palabra, código y enlaces.
	for _, src := range []string{":noexiste:", "a las 10:30:15 h", "ok:tada: y :tada:ok", "`:tada:`", "[:tada:](https://x.dev)", "```\n:tada:\n```"} {
		checkHas(t, richOf(t, src, RichOptions{}), nil, []string{"🎉", `class="emoji"`})
	}
	// Convive con las referencias en el mismo texto.
	checkHas(t, richOf(t, "@13 :tada: #5", RichOptions{}), []string{`href="/e/jighub/cambio/13"`, "🎉", `href="/e/jighub/issues/5"`}, nil)
	for name, e := range emojis {
		if e[0] == "" || e[1] == "" || strings.ToLower(name) != name {
			t.Errorf("emoji %q mal definido", name)
		}
	}
}

func TestFootnotes(t *testing.T) {
	src := "Dato[^a] y otro[^b].\n\n[^a]: primera\n[^b]: segunda con @13\n"
	out := richOf(t, src, RichOptions{IDPrefix: "c-1-"})
	checkHas(t, out, []string{`id="c-1-fnref:1"`, `href="#c-1-fn:1"`, `<li id="c-1-fn:2">`, `title="Volver al texto"`, `role="doc-endnotes"`, `href="/e/jighub/cambio/13"`}, nil)
	// Dos textos con prefijos distintos no repiten ids.
	other := richOf(t, src, RichOptions{IDPrefix: "c-2-"})
	if strings.Contains(other, "c-1-") || !strings.Contains(other, `id="c-2-fn:1"`) {
		t.Errorf("prefijo: %s", other)
	}
	// Sin definición no hay nota.
	checkHas(t, richOf(t, "solo[^x]", RichOptions{}), nil, []string{"doc-noteref"})
	// Intento de inyección por el nombre de la nota.
	checkHas(t, richOf(t, "a[^\"><script>]\n\n[^\"><script>]: x\n", RichOptions{}), nil, []string{"<script"})
}

type localLinker struct{ fakeLinker }

func (localLinker) Local() (string, string) { return "equipo", "jighub" }

func TestOwnURLs(t *testing.T) {
	SetOrigin("https://jighub.dev/")
	defer SetOrigin("")
	render := func(src string) string {
		out, err := RenderRich([]byte(src), localLinker{})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	checkHas(t, render("https://jighub.dev/equipo/jighub/cambio/12"), []string{`<a class="ref ref-land" href="/equipo/jighub/cambio/12">@12</a>`}, nil)
	checkHas(t, render("mira https://jighub.dev/equipo/jighub/issues/7/ y https://JIGHUB.dev/equipo/jighub/propuestas/3"), []string{`href="/equipo/jighub/issues/7">#7</a>`, `href="/equipo/jighub/propuestas/3">#3</a>`}, nil)
	checkHas(t, render("https://jighub.dev/equipo/acuario/cambio/4"), []string{`href="/equipo/acuario/cambio/4">acuario@4</a>`}, nil)
	checkHas(t, render("https://jighub.dev/otra/acuario/cambio/4"), []string{`>otra/acuario@4</a>`}, nil)
	// Quedan como enlaces normales: otro sitio, con ancla o consulta, otras rutas, esquema distinto, número raro, enlace con texto.
	for _, src := range []string{
		"https://github.com/equipo/jighub/cambio/12", "https://jighub.dev/equipo/jighub/cambio/12#c-1", "https://jighub.dev/equipo/jighub/cambio/12?x=1",
		"https://jighub.dev/equipo/jighub/archivo/12", "http://jighub.dev/equipo/jighub/cambio/12", "https://jighub.dev/equipo/jighub/cambio/0",
		"https://jighub.dev/equipo/jighub/cambio/12/archivos", "https://jighub.dev.evil.com/equipo/jighub/cambio/12", "[texto](https://jighub.dev/equipo/jighub/cambio/12)",
		"https://jighub.dev/equipo/jighub/cambio/1x", "https://jighub.dev/../jighub/cambio/12",
	} {
		checkHas(t, render(src), []string{"<a "}, []string{"ref-land", `class="ref`})
	}
	// Intento de inyección: lo que no es un slug no pasa.
	checkHas(t, render("https://jighub.dev/eq\"onclick=\"x/jighub/cambio/12"), nil, []string{"ref-land", `onclick="`})
	// Sin origen configurado no se toca nada.
	SetOrigin("")
	checkHas(t, render("https://jighub.dev/equipo/jighub/cambio/12"), nil, []string{"ref-land"})
}

func TestRichInjection(t *testing.T) {
	src := "<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n[x](javascript:alert(1)) [y](data:text/html;base64,AAAA) [z](vbscript:x)\n\n" +
		"> [!NOTE]\n> <script>alert(2)</script> [a](javascript:1)\n>\n> [b](javascript:1)\n\n:::details <b>x</b>\n<iframe src=//evil></iframe>\n:::\n\n- [ ] <script>x</script> :tada:\n\n" +
		"![i](javascript:alert(1))\n\nnota[^1]\n\n[^1]: pie\n\n<details open><summary>crudo</summary>x</details>\n\n<https://jighub.dev/equipo/jighub/cambio/1>\n"
	SetOrigin("https://jighub.dev")
	defer SetOrigin("")
	for _, o := range []RichOptions{{}, taskOpts, {IDPrefix: `"><script>`}} {
		out := richOf(t, src, o)
		// Lo que sigue a `</script>` en la misma línea es parte del bloque HTML y sale como texto (crudo.go): es el único sitio donde
		// puede leerse «javascript:», una vez, en un párrafo y sin enlace. El enlace markdown de la misma alerta queda sin destino.
		const literal = "<p> [a](javascript:1)\n</p>"
		if n := strings.Count(out, literal); n != 1 {
			t.Errorf("el texto tras </script> debía salir una vez y sin enlazar, salió %d:\n%s", n, out)
		}
		checkHas(t, strings.Replace(out, literal, "", 1), []string{`<a href="">b</a>`}, []string{"alert(", "<script", "<iframe", "<img src=x", "javascript:", "vbscript:", "onerror=", "<details open", "<b>x</b>", "data:text/html"})
	}
}

// Los textos con referencias siguen contando lo mismo que antes y los bloques nuevos no meten referencias de más.
func TestTokensWithBlocks(t *testing.T) {
	src := "> [!NOTE]\n> ver @13\n\n:::details x\n@14 #15\n:::\n\n- [ ] tarea @16 :tada:\n\n```go\n@17\n```\n\nnota[^1] @18\n\n[^1]: pie #19\n"
	got := tokensOf([]byte(src))
	want := []string{"land::13", "land::14", "item::15", "land::16", "land::18", "item::19"}
	if len(got) != len(want) {
		t.Fatalf("tokens = %+v", got)
	}
	for i, tk := range got {
		if tk.Key() != want[i] {
			t.Errorf("token %d = %s, quería %s", i, tk.Key(), want[i])
		}
	}
}

// Render (README, notas de jig) no cambia: sin casillas marcables, alertas, desplegables ni emoji.
func TestRenderUnchanged(t *testing.T) {
	out, err := Render(context.Background(), []byte("> [!NOTE]\n> x\n\n:::details a\nb\n:::\n\n:tada: - [ ] x\n\n- [ ] t\n\n```go\nx := 1\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	checkHas(t, out, []string{"<blockquote>", `<input disabled="" type="checkbox">`, ":tada:", `<pre tabindex="0"><code class="language-go">x := 1`}, []string{"alerta", "desplegable", "<span"})
}

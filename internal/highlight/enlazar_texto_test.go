package highlight

import (
	"strings"
	"testing"
)

func TestLinkText(t *testing.T) {
	for _, c := range []struct{ line, text, want string }{
		{`<span class="hl-s">&#34;a/b&#34;</span>`, "a/b", `<span class="hl-s">&#34;<a class="sim-mod" href="/x">a/b</a>&#34;</span>`},
		{`<span class="hl-nn">a</span><span class="hl-o">.</span><span class="hl-nn">b</span>`, "a.b",
			`<a class="sim-mod" href="/x"><span class="hl-nn">a</span><span class="hl-o">.</span><span class="hl-nn">b</span></a>`},
		{`<span class="hl-k">pub(crate)</span> mod c;`, "c", `<span class="hl-k">pub(crate)</span> mod <a class="sim-mod" href="/x">c</a>;`},
	} {
		if got, ok := LinkText(c.line, c.text, "sim-mod", "/x"); !ok || got != c.want {
			t.Errorf("%s: %s", c.line, got)
		}
	}
	// El texto que solo está en una etiqueta, o que partiría las etiquetas, no se enlaza; el enlace va escapado.
	for _, c := range []struct{ line, text string }{
		{`<span class="hl-s">x</span>`, "span"},
		{`<span class="a">uno dos</span> tres`, "dos tres"},
		{`sin cerrar <span`, "cerrar"},
		{strings.Repeat("a", 100_000), "a"},
		{"abc", ""},
	} {
		if got, ok := LinkText(c.line, c.text, "sim-mod", "/x"); ok {
			t.Errorf("%.40q: no debía enlazar, dio %.80q", c.line, got)
		}
	}
	if got, _ := LinkText("mod a;", "a", "sim-mod", `/x"><script>`); strings.Contains(got, "<script>") {
		t.Errorf("dirección sin escapar: %s", got)
	}
}

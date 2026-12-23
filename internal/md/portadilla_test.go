package md

import (
	"strings"
	"testing"
)

func TestFrontMatter(t *testing.T) {
	table, rest, ok := splitFrontMatter([]byte("---\ntitle: <b>Hola</b>\ntags: [a, b]\nautor: {nombre: Ana}\nbase: &x 1\notra: *x\n---\n# Cuerpo\n"))
	if !ok || string(rest) != "# Cuerpo\n" {
		t.Fatalf("no separó: %v %q", ok, rest)
	}
	for _, want := range []string{`<th scope="row">title</th><td>&lt;b&gt;Hola&lt;/b&gt;</td>`, "<td>a, b</td>", "<td>nombre: Ana</td>", "<td>*x</td>"} {
		if !strings.Contains(table, want) {
			t.Errorf("falta %q en %s", want, table)
		}
	}
	for _, src := range []string{"# Título\n---\n", "---\n\nUna raya y texto.\n\n---\n", "---\n- lista\n---\n", "---\nsin: cerrar\n",
		"---\n---\n", "---\n: [\n---\n", "---\nk: " + strings.Repeat("v", maxFrontBytes) + "\n---\n"} {
		if _, _, ok := splitFrontMatter([]byte(src)); ok {
			t.Errorf("no es una cabecera: %q", src[:min(len(src), 40)])
		}
	}
	out, err := RenderReadme([]byte("---\ntitle: Uno\n---\ntexto\n"), HTMLOptions{FrontMatter: true})
	if err != nil || !strings.Contains(out, `class="portadilla"`) || !strings.Contains(out, "<p>texto</p>") || strings.Contains(out, "<hr") {
		t.Errorf("pintado: %v %s", err, out)
	}
	if out, _ := RenderReadme([]byte("---\ntitle: Uno\n---\ntexto\n"), HTMLOptions{}); strings.Contains(out, "portadilla") {
		t.Errorf("sin pedirlo no hay tabla: %s", out)
	}
}

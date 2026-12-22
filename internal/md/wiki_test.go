package md

import (
	"strings"
	"testing"
)

func TestWikiSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Cómo se despliega":      "como-se-despliega",
		"  ¿Qué hay?  ":          "que-hay",
		"A/B -- prueba":          "a-b-prueba",
		"Nueva":                  "",
		"../../etc":              "etc",
		"-":                      "",
		"日本":                     "",
		strings.Repeat("a", 200): strings.Repeat("a", 80),
	} {
		if got := WikiSlug(in); got != want {
			t.Errorf("WikiSlug(%q) = %q, quería %q", in, got, want)
		}
		if got := WikiSlug(WikiSlug(in)); got != want {
			t.Errorf("WikiSlug no es estable con %q: %q", in, got)
		}
	}
}

func TestWikiEnlaces(t *testing.T) {
	links := &WikiLinks{Base: "/o/p/wiki", Slugs: []string{"claves"}, New: true}
	render := func(src string, w *WikiLinks) string {
		t.Helper()
		out, err := renderRich([]byte(src), nil, RichOptions{Wiki: w})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for src, want := range map[string]string{
		"[[Claves]]":            `href="/o/p/wiki/claves"`,
		"[[Claves|las llaves]]": ">las llaves</a>",
		"[[Otra cosa]]":         `href="/o/p/wiki/nueva?titulo=Otra+cosa"`,
		"[ver](claves)":         `href="/o/p/wiki/claves"`,
		"![x](-/imagen/0a1b2c3d-0000-0000-0000-000000000000)": `src="/o/p/wiki/-/imagen/0a1b2c3d-0000-0000-0000-000000000000"`,
		"`[[Claves]]`": "[[Claves]]",
	} {
		if got := render(src, links); !strings.Contains(got, want) {
			t.Errorf("%q: %s", src, got)
		}
	}
	for _, src := range []string{`[["><script>alert(1)</script>]]`, `[[a|<img src=x onerror=alert(1)>]]`, "[[javascript:alert(1)]]"} {
		got := render(src, links)
		for _, bad := range []string{"<script", "<img src=x", `href="javascript:`} {
			if strings.Contains(got, bad) {
				t.Errorf("%q deja %q: %s", src, bad, got)
			}
		}
	}
	// Los encabezados llevan id (como en un README) y dos iguales no lo repiten; `#sección` llega con él (shell.js).
	got := render("## Antes de empezar\n\n## Antes de empezar\n", links)
	for _, id := range []string{`id="u-antes-de-empezar"`, `id="u-antes-de-empezar-1"`} {
		if !strings.Contains(got, id) {
			t.Errorf("sin %s: %s", id, got)
		}
	}
	// Fuera de la wiki los corchetes dobles son texto.
	if got := render("[[Claves]]", nil); strings.Contains(got, "<a ") {
		t.Errorf("enlazó fuera de la wiki: %s", got)
	}
}

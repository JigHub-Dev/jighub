package md

import (
	"slices"
	"strings"
	"testing"
)

// Sale cada destino, <img> y `[[…]]` por orden; nada de lo que va dentro de código, fórmulas o comentarios.
func TestWikiRefs(t *testing.T) {
	src := strings.Join([]string{
		"[![a](a.png)](Otra) ![b](<con espacio.png> \"título\")",
		"[r]: c.png",
		`<p><img src="d.png" alt="D"></p>`,
		"[[texto|Página]] '[[no]] \\[[no]] [[1]](e.png)",
		"`![no](no.png) [[no]]` $[[no]]$",
		"    [[no]] ![no](no.png)",
		"```\n[[no]] ![no](no.png) <img src=\"no.png\">\n```",
		"<!-- [[no]] ![no](no.png) -->",
	}, "\n\n")
	refs, err := wikiRefsHere(src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range refs {
		got = append(got, r.Text)
	}
	want := []string{"a.png", "Otra", "con espacio.png", "c.png", "d.png", "texto|Página", "e.png"}
	if !slices.Equal(got, want) {
		t.Errorf("salió %q, quería %q", got, want)
	}
	for _, r := range refs {
		if r.Kind == WikiRefImg && (r.Alt != "D" || r.Before == "" || r.After == "") {
			t.Errorf("el <img> dentro de un bloque de HTML: %+v", r)
		}
	}
}

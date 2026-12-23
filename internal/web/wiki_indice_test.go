package web

import (
	"jighub/internal/web/vistas/vtrabajo"
	"testing"
)

func TestIndiceDeUnaPaginaDeLaWiki(t *testing.T) {
	doc := `<h2 id="wiki-uno">Uno</h2><p>a</p><h3 class="x" id="wiki-dos"><code>a &amp; b</code></h3><h2 id="wiki-tres">Tres</h2>`
	got := wikiIndexOf(doc)
	want := []vtrabajo.WikiHeading{{ID: "wiki-uno", Text: "Uno"}, {ID: "wiki-dos", Text: "a & b", Sub: true}, {ID: "wiki-tres", Text: "Tres"}}
	if len(got) != len(want) {
		t.Fatalf("índice: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("apartado %d: %+v", i, got[i])
		}
	}
	if wikiIndexOf(`<h2 id="a">A</h2><h2 id="b">B</h2>`) != nil {
		t.Error("con dos apartados no hay índice")
	}
}

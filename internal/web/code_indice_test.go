package web

import (
	"jighub/internal/web/vistas/vbase"
	"slices"
	"testing"
)

func TestFileOutline(t *testing.T) {
	doc := `<h3 id="u-uno">Uno <code>a&amp;b</code></h3><p>x</p><h4 class="c" id="u-dos">Dos</h4><h6 id="u-tres"><a href="#x">Tres</a></h6><h3 id="u-vacio"> </h3>`
	got := fileOutline(doc)
	want := []vbase.HomeHeading{{ID: "u-uno", Text: "Uno a&b"}, {ID: "u-dos", Text: "Dos", Level: 1}, {ID: "u-tres", Text: "Tres", Level: 2}}
	if !slices.Equal(got, want) {
		t.Errorf("índice: %+v", got)
	}
	if got := fileOutline(`<h3 id="u-solo">Solo</h3>`); got != nil {
		t.Errorf("con un encabezado no hay índice: %+v", got)
	}
}

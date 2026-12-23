package md

import (
	"slices"
	"testing"
)

func TestLinksToLines(t *testing.T) {
	SetOrigin("https://jighub.test")
	t.Cleanup(func() { SetOrigin("") })
	src := "Mira https://jighub.test/acme/web/archivo/@12/src/a%20b.go#L3-L9 y [esto](/acme/web/archivo/@7/src/a%20b.go#L20).\n" +
		"<https://jighub.test/ACME/Web/archivo/%4012/src/a%20b.go#L9-3>\n" + // repetido, al revés y escapado
		"https://jighub.test/acme/web/archivo/src/a%20b.go#L1 y https://jighub.test/acme/web/archivo/@verde/src/a%20b.go#L2\n" +
		"https://otro.example/acme/web/archivo/@12/src/a%20b.go#L4\n" + // otro sitio
		"https://jighub.test/acme/web/archivo/@12/src/otro.go#L4\n" +
		"https://jighub.test/acme/otra/archivo/@12/src/a%20b.go#L5\n" +
		"https://jighub.test/acme/web/archivo/v1@3/src/a%20b.go#L6\n" // otro tronco
	got := LinksToLines(src, "acme", "web", "", "src/a b.go")
	want := []LineSpan{{12, 3, 9}, {7, 20, 20}, {0, 1, 1}, {0, 2, 2}}
	if !slices.Equal(got, want) {
		t.Errorf("principal: %v, quería %v", got, want)
	}
	if got := LinksToLines(src, "acme", "web", "v1", "src/a b.go"); !slices.Equal(got, []LineSpan{{3, 6, 6}}) {
		t.Errorf("en v1: %v", got)
	}
	if got := LinksToLines(src, "acme", "web", "", "src/a"); got != nil {
		t.Errorf("otra ruta: %v", got)
	}
}

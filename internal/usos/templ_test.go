package usos

import (
	"slices"
	"strings"
	"testing"
)

func TestTemplUses(t *testing.T) {
	o := &Origin{Name: "Button", Path: "ui/button.templ", Family: famGo}
	mods := []goMod{parseGoMod("go.mod", "module example.com/lib\n")}
	if note := goOrigin(o, mods, "package ui\n\ntempl Button() {\n}\n"); note != "" {
		t.Fatal(note)
	}
	dep := []goMod{parseGoMod("go.mod", "module example.com/app\n\nrequire example.com/lib v1.0.0\n")}
	src := `package web

import "example.com/lib/ui"

templ Page() {
	// ui.Button no cuenta
	<a href="https://x.test/ui.Button" title="ui.Button">Don't</a>
	@ui.Button()
	<p>ui.Button es un botón</p>
}
`
	f, ok := goUses(o, dep, "page.templ", src)
	if !ok || f.Certainty != Sure {
		t.Fatalf("%v %+v", ok, f)
	}
	var lines []int
	for _, l := range f.Lines {
		lines = append(lines, l.Line)
	}
	if !slices.Contains(lines, 8) || slices.Contains(lines, 6) || slices.Contains(lines, 7) {
		t.Errorf("líneas %v", lines)
	}
	if _, ok := goUses(o, dep, "page.templ", "package web\n\ntempl P() {\n\t@ui.Button()\n}\n"); ok {
		t.Error("sin importarlo no es un uso")
	}
	if got := External("page.templ", src); !slices.Contains(got, "Button") {
		t.Errorf("de fuera: %v", got)
	}
}

func TestTemplMaskHostile(t *testing.T) {
	for _, src := range []string{strings.Repeat(`"\`, 200_000), strings.Repeat("/*", 200_000), strings.Repeat("<!--", 100_000), "\"", "//", "/*"} {
		if got := templMask(src); len(got) != len(src) {
			t.Fatalf("cambió de largo: %d y %d", len(got), len(src))
		}
	}
}

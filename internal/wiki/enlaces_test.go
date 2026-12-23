package wiki

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/md"
)

func TestEnlacesRotos(t *testing.T) {
	const base = "/o/p/wiki"
	const here, gone = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002"
	body := `[[Guía]] [[Falta]] [[Falta|otra vez]] [a](guia) [b](guia#uso) [c](Guia.md) [d](./nada) [e](/o/p/wiki/guia/historia)
[f](/o/p/wiki/nada) [g](https://ejemplo.net/nada) [h](../issues/1) [i](#seccion) [j](mailto:a@b.c) [k](/o/p/issues/2)
![si](-/imagen/` + here + `) ![no](-/imagen/` + gone + `) [l](nueva?titulo=X)

[ref]: otra-que-no
` + "\n```\n[[En código]] [x](en-codigo)\n```\n"
	refs, err := md.WikiRefs(context.Background(), body)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range brokenIn(refs, base, "guia", []string{"guia"}, map[string]bool{here: true}, nil) {
		s := b.Target
		if b.Suggestion != "" {
			s += " -> " + b.Suggestion
		}
		got = append(got, s)
	}
	want := []string{"[[Falta]]", "Guia.md -> guia", "./nada", "/o/p/wiki/nada", "-/imagen/" + gone, "otra-que-no"}
	if !slices.Equal(got, want) {
		t.Errorf("rotos: %q\nse esperaba %q", got, want)
	}
}

func TestEnlacesASeccionesQueNoEstan(t *testing.T) {
	const base = "/o/p/wiki"
	pages := map[string]string{
		"guia": "# Uso diario\n\n## Año nuevo\n\nCon nota[^1].\n\n[^1]: La nota.\n",
		"yo":   "## Aquí\n",
	}
	body := `[a](guia#uso-diario) [b](guia#A%C3%B1o-nuevo) [c](guia#año-nuevo) [d](guia#) [e](guia#no-esta) [f](/o/p/wiki/guia#tampoco)
[g](#aqui) [h](#alla) [i](guia/historia#x) [j](grande#x) [k](guia#u-uso-diario)`
	refs, err := md.WikiRefs(context.Background(), body)
	if err != nil {
		t.Fatal(err)
	}
	anchors := func(slug string) map[string]bool {
		src, ok := pages[slug]
		if !ok {
			return nil // no cupo: no se sabe
		}
		ids, ok := md.WikiAnchors(context.Background(), src)
		if !ok {
			t.Fatalf("no se pintó %s", slug)
		}
		return ids
	}
	var got []string
	for _, b := range brokenIn(refs, base, "yo", []string{"grande", "guia", "yo"}, nil, anchors) {
		if !b.Section {
			t.Errorf("%q no va marcado como sección", b.Target)
		}
		got = append(got, b.Target)
	}
	want := []string{"guia#no-esta", "/o/p/wiki/guia#tampoco", "#alla"}
	if !slices.Equal(got, want) {
		t.Errorf("rotos: %q\nse esperaba %q", got, want)
	}
}

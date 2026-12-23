package wiki

import (
	"testing"

	"jighub/internal/md"
)

func TestActualizarEnlaces(t *testing.T) {
	const base = "/o/p/wiki"
	old := map[string]bool{"arranque": true}
	to := PageRef{Slug: "guia-de-inicio", Title: "Guía de inicio"}
	for src, want := range map[string]string{
		"ver [[Arranque]] y [[Arranque|esto]]":   "ver [[Guía de inicio]] y [[Guía de inicio|esto]]",
		"| [[Arranque\\|a]] |":                   "| [[Guía de inicio\\|a]] |",
		"[x](arranque#paso) [y](./arranque)":     "[x](guia-de-inicio#paso) [y](./guia-de-inicio)",
		"[h](/o/p/wiki/arranque/historia)":       "[h](/o/p/wiki/guia-de-inicio/historia)",
		"[fuera](https://example.com/arranque)":  "[fuera](https://example.com/arranque)",
		"![i](arranque) `[[Arranque]]` arranque": "![i](arranque) `[[Arranque]]` arranque",
		"[otra](arranque-2) [[Arranque 2]]":      "[otra](arranque-2) [[Arranque 2]]",
	} {
		refs, err := md.WikiRefs(t.Context(), src)
		if err != nil {
			t.Fatal(err)
		}
		if got, changed := relinkBody(src, refs, base, old, to); got != want || changed != (got != src) {
			t.Errorf("%q: %q (cambió: %v), quería %q", src, got, changed, want)
		}
	}
	// Una dirección con final (su título ya no la produce) se enlaza por la dirección, dejando lo que se leía.
	src := "[[Arranque]]"
	refs, err := md.WikiRefs(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := relinkBody(src, refs, base, old, PageRef{Slug: "secreto-1a2b3c4d", Title: "Secreto"})
	if want := "[[secreto-1a2b3c4d|Arranque]]"; got != want {
		t.Errorf("%q, quería %q", got, want)
	}
}

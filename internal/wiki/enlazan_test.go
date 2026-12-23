package wiki

import (
	"testing"

	"jighub/internal/md"
)

func TestEnlazaA(t *testing.T) {
	targets := map[string]bool{"guia-de-inicio": true, "arranque": true}
	for src, want := range map[string]bool{
		"ver [[Guía de inicio]]":                        true,
		"ver [[Guía de inicio|la guía]]":                true,
		"[aquí](guia-de-inicio#paso-2)":                 true,
		"[aquí](/o/p/wiki/arranque)":                    true,
		"[historia](./guia-de-inicio/historia)":         true,
		"[otra](guia-de-inicio/otra-cosa)":              false,
		"[fuera](https://example.com/guia-de-inicio)":   false,
		"![imagen](guia-de-inicio)":                     false,
		"la guía de inicio, sin enlace; [x](otra-cosa)": false,
	} {
		refs, err := md.WikiRefs(t.Context(), src)
		if err != nil {
			t.Fatal(err)
		}
		if got := linksTo(refs, "/o/p/wiki", targets); got != want {
			t.Errorf("%q: %v, quería %v", src, got, want)
		}
	}
}

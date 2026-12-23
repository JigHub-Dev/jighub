package web_test

import (
	"testing"

	"jighub/internal/web"
)

// Los relacionados salen de los enlaces entre artículos, sin repetir la propia página, y cada página se sirve con ellos.
func TestAyudaArticulosRelacionados(t *testing.T) {
	h, err := web.LoadHelp()
	if err != nil {
		t.Fatal(err)
	}
	con := ""
	for _, p := range h.Pages {
		rel := h.Related(p)
		if len(rel) > 4 {
			t.Errorf("%s: demasiados relacionados", p.Slug)
		}
		for _, q := range rel {
			if q.Slug == p.Slug {
				t.Errorf("%s: se relaciona consigo misma", p.Slug)
			}
		}
		if con == "" && len(rel) > 0 {
			con = p.Slug
		}
	}
	if con == "" {
		t.Fatal("ningún artículo tiene relacionados")
	}
	expect(t, newEnv(t).get(t, "/ayuda/"+con), 200, "Artículos relacionados")
}

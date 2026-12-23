package web_test

import (
	"strings"
	"testing"

	"jighub/internal/web"
)

// Un resultado de la búsqueda lleva al apartado donde está lo buscado, y ese apartado existe en la página.
func TestAyudaBuscaHastaElApartado(t *testing.T) {
	h, err := web.LoadHelp()
	if err != nil {
		t.Fatal(err)
	}
	// «Reputación interna» es un apartado de «Comunidad».
	var found bool
	for _, hit := range h.Search("reputacion interna") {
		if hit.Page.Slug != "comunidad" {
			continue
		}
		found = true
		if hit.Anchor != "reputacion-interna" || hit.Section != "Reputación interna" || hit.Href() != "/ayuda/comunidad#reputacion-interna" {
			t.Errorf("apartado equivocado: %q %q %q", hit.Anchor, hit.Section, hit.Href())
		}
	}
	if !found {
		t.Error("la búsqueda no encontró la página de comunidad")
	}
	// Lo que ya dice el título lleva a la página desde arriba.
	if res := h.Search("tokens"); len(res) == 0 || res[0].Anchor != "" || res[0].Href() != "/ayuda/tokens" {
		t.Errorf("con el título basta la página: %+v", res)
	}
	// Todo apartado de un resultado es un encabezado de su página.
	for _, q := range []string{"agente", "token", "verde", "borrar", "seguir", "jh"} {
		for _, hit := range h.Search(q) {
			if hit.Anchor != "" && !strings.Contains(hit.Page.HTML, `id="`+hit.Anchor+`"`) {
				t.Errorf("%s en %s: el ancla %q no está en la página", q, hit.Page.Slug, hit.Anchor)
			}
		}
	}
	// Las páginas con «##» tienen su lista «En esta página».
	if p, ok := h.Page("comunidad"); !ok || len(p.Headings) < 3 {
		t.Error("faltan los apartados de «En esta página»")
	}
}

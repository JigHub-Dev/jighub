package web_test

import (
	"strings"
	"testing"
)

func TestWikiEnLaBusquedaSegunLoQueSePuedeLeer(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Rotación de llaves", "El procedimiento del albaricoque.", "")
	const href = wikiBase + "/rotacion-de-llaves"

	expect(t, w.get(t, "/buscar?q=albaricoque"), 200, "Wiki", href, "albaricoque")
	expect(t, w.get(t, "/buscar?q=rotaci&tipo=wiki"), 200, href)
	expect(t, w.get(t, "/paleta?q=rotaci&en=equipo/jig"), 200, `"k":"wiki"`, href)
	expect(t, w.get(t, "/paleta?q=rotaci"), 200, `"k":"wiki-otros"`, href)

	// Privado: quien no lo lee no ve ni el título, ni el texto, ni la dirección.
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	for _, path := range []string{"/buscar?q=albaricoque", "/buscar?q=albaricoque&tipo=wiki", "/paleta?q=rotaci&en=equipo/jig", "/paleta?q=rotaci"} {
		res := w.as(w.leo).get(t, path)
		if res.Code != 200 || strings.Contains(res.Body.String(), "rotacion-de-llaves") || strings.Contains(res.Body.String(), "Rotación de llaves") {
			t.Errorf("%s enseña la wiki de un privado: %d", path, res.Code)
		}
	}

	// Oculta por moderación: no sale ni para quien modera.
	w.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'ana' FROM conv_comments WHERE id = (SELECT comment_id FROM wiki_pages WHERE slug = 'rotacion-de-llaves')`)
	for _, path := range []string{"/buscar?q=albaricoque", "/paleta?q=rotaci&en=equipo/jig"} {
		res := w.as(w.ana).get(t, path)
		if res.Code != 200 || strings.Contains(res.Body.String(), href) {
			t.Errorf("%s enseña una página oculta: %d", path, res.Code)
		}
	}
}

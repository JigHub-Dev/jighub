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

	// Quien bloqueó a la autora de la versión vigente, o está bloqueado en el proyecto, no la recibe; el resto sí.
	leo, ana := mustUser(t, w.env, "leo"), mustUser(t, w.env, "ana")
	w.sql(t, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, leo.ID, ana.ID)
	if res := w.as(w.leo).get(t, "/buscar?q=albaricoque"); strings.Contains(res.Body.String(), href) {
		t.Error("trae la página de quien bloqueó")
	}
	if res := w.as(w.leo).get(t, "/paleta?q=rotaci&en=equipo/jig"); strings.Contains(res.Body.String(), href) {
		t.Error("la paleta trae la página de quien bloqueó")
	}
	expect(t, w.as(w.carla).get(t, "/paleta?q=rotaci"), 200, href)
	expect(t, w.as(w.carla).get(t, "/buscar?q=albaricoque"), 200, href)
	w.sql(t, `INSERT INTO project_blocks (project_id, user_id, reason) VALUES ($1, $2, 'prueba')`, w.project.ID, mustUser(t, w.env, "carla").ID)
	if res := w.as(w.carla).get(t, "/buscar?q=albaricoque"); strings.Contains(res.Body.String(), href) {
		t.Error("trae la página de un proyecto que bloqueó a quien busca")
	}
	if res := w.as(w.carla).get(t, "/paleta?q=rotaci"); strings.Contains(res.Body.String(), href) {
		t.Error("la paleta trae la página de un proyecto que bloqueó a quien busca")
	}
	w.as(w.ana)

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

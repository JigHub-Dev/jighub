package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La pantalla: primero enseña, al aplicar cambia, y quien no administra el destino no cambia nada aunque mande el formulario.
// docs/diseno/copiar-ajustes.md.
func TestCopiarAjustesEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'otro', 'otro', 'otro', 'public' FROM organizations WHERE slug = 'equipo'`)
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO labels (org_id, project_id, name, color, description) SELECT org_id, id, 'pagos', 'dc2626', '' FROM projects WHERE slug = 'jig'`)
	const path = "/orgs/equipo/copiar-ajustes"
	const count = `SELECT count(*) FROM labels l JOIN projects p ON p.id = l.project_id WHERE p.slug = 'otro' AND l.color = $1`

	if w := e.get(t, path); w.Code != http.StatusOK || !strings.Contains(body(w), `value="otro"`) {
		t.Fatalf("formulario: %d", w.Code)
	}
	form := url.Values{"origen": {"jig"}, "destino": {"otro"}, "que": {"labels"}}
	if b := body(e.cpost(t, path, form)); !strings.Contains(b, "Vista previa") || !strings.Contains(b, "pagos") {
		t.Fatal("la vista previa no enseña el cambio")
	}
	if e.cuenta(t, count, "dc2626") != 0 {
		t.Fatal("la vista previa cambió algo")
	}
	form.Set("aplicar", "si")
	if w := e.cpost(t, path, form); w.Code != http.StatusOK || !strings.Contains(body(w), "Resultado") {
		t.Fatalf("aplicar: %d", w.Code)
	}
	if e.cuenta(t, count, "dc2626") != 1 {
		t.Fatal("no se copió la etiqueta")
	}

	// Encender una sección apagada se dice en la vista previa y junto al botón de aplicar.
	e.sql(t, `UPDATE projects SET wiki_off = true WHERE slug = 'otro'`)
	b := body(e.cpost(t, path, url.Values{"origen": {"jig"}, "destino": {"otro"}, "que": {"sections"}}))
	for _, want := range []string{"se encenderían secciones que hoy están apagadas: Wiki", "Al aplicar se encienden", "Aplicar y encender esas secciones"} {
		if !strings.Contains(b, want) {
			t.Errorf("la vista previa no dice %q", want)
		}
	}
	if e.cuenta(t, `SELECT count(*) FROM projects WHERE slug = 'otro' AND wiki_off`) != 1 {
		t.Fatal("la vista previa encendió la wiki")
	}
	if !strings.Contains(b, `value="otro:wiki"`) {
		t.Error("la confirmación no lleva lo avisado")
	}
	// Sin lo avisado (como si la wiki se hubiera apagado después de mirar) no se enciende, y se dice.
	sections := url.Values{"origen": {"jig"}, "destino": {"otro"}, "que": {"sections"}, "aplicar": {"si"}}
	if !strings.Contains(body(e.cpost(t, path, sections)), "sigue apagada") {
		t.Error("no dice que la deja apagada")
	}
	if e.cuenta(t, `SELECT count(*) FROM projects WHERE slug = 'otro' AND wiki_off`) != 1 {
		t.Fatal("encendió la wiki sin avisar")
	}
	sections.Set("encender", "otro:wiki")
	e.cpost(t, path, sections)
	if e.cuenta(t, `SELECT count(*) FROM projects WHERE slug = 'otro' AND wiki_off`) != 0 {
		t.Fatal("no encendió la wiki avisada")
	}

	e.sql(t, `UPDATE labels SET color = '16a34a' WHERE name = 'pagos' AND project_id = (SELECT id FROM projects WHERE slug = 'jig')`)
	e.addUser(t, "leo", "reader", false)
	e.cookie = e.loginAs(t, "leo")
	if b := body(e.cpost(t, path, form)); !strings.Contains(b, "No administras este proyecto") {
		t.Error("no dice por qué no lo toca")
	}
	if e.cuenta(t, count, "16a34a") != 0 {
		t.Fatal("cambió sin administrar el destino")
	}

	e.addUser(t, "nina", "", false)
	e.cookie = e.loginAs(t, "nina")
	if w := e.cpost(t, path, form); w.Code != http.StatusNotFound {
		t.Errorf("sin ser de la organización: %d", w.Code)
	}
}

package web_test

import (
	"strings"
	"testing"
)

// «Descargar tus datos» lleva los cambios dados por vistos y lo que se mandó deshacer; de un proyecto que ya no se lee, sin
// su motivo ni su nombre.
func TestDescargarMisDatosLlevaLoVistoYLoDeshecho(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra')`)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'nombre-reservado', 'x', 'otra-reservado', 'private' FROM organizations WHERE slug = 'otra'`)
	e.sql(t, `INSERT INTO change_seen (user_id, project_id, tx) SELECT u.id, p.id, 4321 FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = 'ana'`)
	e.sql(t, `INSERT INTO request_undos (id, project_id, source_kind, source, motive, created_by)
		SELECT gen_random_uuid(), p.id, 'task', 'tarea-' || p.slug, 'motivo-' || p.slug, u.id FROM projects p, users u
		WHERE p.slug IN ('jig', 'nombre-reservado') AND u.handle = 'ana'`)

	raw := expect(t, e.get(t, "/ajustes/datos/descargar"), 200, `"cambio": 4321`, "motivo-jig", "tarea-jig", `"idioma_elegido"`)
	for _, mal := range []string{"motivo-nombre-reservado", "tarea-nombre-reservado", "proyecto_id"} {
		if strings.Contains(raw, mal) {
			t.Errorf("el archivo no debe llevar %q", mal)
		}
	}
}

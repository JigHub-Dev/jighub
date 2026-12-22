package web_test

import (
	"strings"
	"testing"
)

// Lo que se sigue en un proyecto que ya no se puede leer no lleva su nombre de ahora: pudo cambiar después de perder el acceso.
func TestDescargarMisDatosNoNombraLoQueSigueSinAcceso(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra')`)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'nombre-reservado', 'x', 'otra-reservado', 'private' FROM organizations WHERE slug = 'otra'`)
	e.sql(t, `INSERT INTO path_watches (project_id, user_id, path, tx) SELECT p.id, u.id, 'ruta-de-ana', 1 FROM projects p, users u WHERE p.slug = 'nombre-reservado' AND u.handle = 'ana'`)
	e.sql(t, `INSERT INTO release_watches (project_id, user_id, marker) SELECT p.id, u.id, 'marcador-de-ana' FROM projects p, users u WHERE p.slug = 'nombre-reservado' AND u.handle = 'ana'`)

	raw := expect(t, e.get(t, "/ajustes/datos/descargar"), 200, "ruta-de-ana", "marcador-de-ana", "un proyecto al que ya no tienes acceso")
	for _, mal := range []string{"nombre-reservado", "proyecto_id"} {
		if strings.Contains(raw, mal) {
			t.Errorf("el archivo no debe llevar %q", mal)
		}
	}
}

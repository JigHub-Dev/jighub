package web_test

import (
	"strings"
	"testing"
)

// Van los marcadores que da jig, las notas de incidentes y la portada de este proyecto; no las de otro.
func TestExportarProyectoMarcadoresNotasYPortada(t *testing.T) {
	e := exportEnv(t)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility)
		SELECT id, 'otro', 'otro', 'otro', 'private' FROM organizations WHERE slug = 'equipo'`)
	for _, n := range []struct{ project, body string }{{"jig", "nota-del-incidente"}, {"otro", "nota-de-otro-proyecto"}} {
		e.sql(t, `INSERT INTO incident_notes (project_id, incident_id, author_id, body)
			SELECT p.id, 7, u.id, $2 FROM projects p, users u WHERE p.slug = $1 AND u.handle = 'ana'`, n.project, n.body)
	}
	e.sql(t, `INSERT INTO project_covers (project_id, mime, data, version) SELECT id, 'image/png', convert_to('imagen-de-portada', 'UTF8'), 'v1'
		FROM projects WHERE slug = 'jig'`)

	id := e.pedirExportacion(t)
	files := e.bajarExportacion(t, id)
	for name, want := range map[string]string{
		"marcadores.jsonl": "motivo-del-marcador", "incidentes/notas.jsonl": "nota-del-incidente", "portada.png": "imagen-de-portada",
	} {
		if !strings.Contains(files[name], want) {
			t.Errorf("%s sin %q: %s", name, want, files[name])
		}
	}
	all := strings.Builder{}
	for name, content := range files {
		all.WriteString(name + "\n" + content + "\n")
	}
	for _, no := range []string{"nota-de-otro-proyecto"} {
		if strings.Contains(all.String(), no) {
			t.Errorf("no puede ir %q", no)
		}
	}
	e.sql(t, `DELETE FROM incident_notes WHERE body = 'nota-del-incidente'`)
	if got := e.estadoDeExportacion(t, id); got != "expired" {
		t.Errorf("tras eliminar una nota: %s", got)
	}
}

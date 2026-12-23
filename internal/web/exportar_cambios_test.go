package web_test

import (
	"strings"
	"testing"
)

// El archivo lleva lo dicho de los cambios ya dentro (registro, revisiones, peticiones y comentarios) y nada de lo que no
// debe salir: lo de otro proyecto, lo oculto, lo borrado, un borrador sin enviar ni el correo de una firma.
func TestExportarProyectoLoDichoDeLosCambios(t *testing.T) {
	e := exportEnv(t)
	beto := e.addUser(t, "beto", "owner", false)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility)
		SELECT id, 'otro', 'otro', 'otro', 'private' FROM organizations WHERE slug = 'equipo'`)
	for _, c := range []struct{ project, motive, human string }{
		{"jig", "motivo-del-cambio", "Carla Ruiz <carla@correo-privado.test>"},
		{"otro", "motivo-de-otro-proyecto", "dario@correo-privado.test"},
	} {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
			SELECT id, 90001, 90000, 'land', 'codex', $2, $3, 'tarea', 'c-01', 1, true, now() FROM projects WHERE slug = $1`, c.project, c.human, c.motive)
	}
	e.sql(t, `INSERT INTO trunk_notes (project_id, tx, notes)
		SELECT id, 90001, E'notas-del-cambio\nSigned-off-by: Eva Sol <eva@correo-privado.test>' FROM projects WHERE slug = 'jig'`)
	for _, c := range []struct{ project, text string }{{"jig", "revision-del-cambio"}, {"otro", "revision-de-otro-proyecto"}} {
		e.sql(t, `INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_name, body)
			SELECT id, 90001, 'concern', 'user', 'beto', $2 FROM projects WHERE slug = $1`, c.project, c.text)
		e.sql(t, `INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_by_kind, requested_by_name, note)
			SELECT id, 90001, 'beto', 'user', 'user', 'ana', $2 FROM projects WHERE slug = $1`, c.project, "peticion-"+c.text)
		e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
			SELECT id, 'land', '90001', 'user', 'beto', $2 FROM projects WHERE slug = $1`, c.project, "comentario-"+c.text)
	}
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		SELECT id, 'land', '90001', 'user', 'beto', 'comentario-moderado' FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, reason, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'spam', 'ana' FROM conv_comments WHERE body = 'comentario-moderado'`)
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body, deleted_at)
		SELECT id, 'land', '90001', 'user', 'beto', 'comentario-borrado', now() FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body, anchor_path, anchor_side, anchor_line, pending_by)
		SELECT id, 'land', '90001', 'user', 'beto', 'comentario-sin-enviar', 'README.md', 'new', 1, $1 FROM projects WHERE slug = 'jig'`, beto.ID)

	id := e.pedirExportacion(t)
	files := e.bajarExportacion(t, id)
	for name, want := range map[string][]string{
		"cambios/registro.jsonl":          {"motivo-del-cambio", "notas-del-cambio", "Signed-off-by: Eva Sol", `"persona":"Carla Ruiz"`},
		"cambios/revisiones.jsonl":        {"revision-del-cambio", `"veredicto":"concern"`},
		"cambios/peticiones.jsonl":        {"peticion-revision-del-cambio"},
		"cambios/90001/comentarios.jsonl": {"comentario-revision-del-cambio"},
		"LEEME.md":                        {"`cambios/`", "Comentarios sobre cambios ocultos por moderación, que van sin texto: 1."},
	} {
		for _, s := range want {
			if !strings.Contains(files[name], s) {
				t.Errorf("%s sin %q: %s", name, s, files[name])
			}
		}
	}
	all := strings.Builder{}
	for name, content := range files {
		all.WriteString(name + "\n" + content + "\n")
	}
	for _, no := range []string{"motivo-de-otro-proyecto", "revision-de-otro-proyecto", "comentario-moderado", "comentario-borrado",
		"comentario-sin-enviar", "correo-privado.test"} {
		if strings.Contains(all.String(), no) {
			t.Errorf("no puede ir %q", no)
		}
	}
	// Eliminar el texto de una revisión caduca el archivo ya preparado.
	e.sql(t, `UPDATE land_reviews SET body = '', body_purged_at = now(), body_purged_by = 'ana' WHERE body = 'revision-del-cambio'`)
	if got := e.estadoDeExportacion(t, id); got != "expired" {
		t.Errorf("tras eliminar el texto de una revisión: %s", got)
	}
}

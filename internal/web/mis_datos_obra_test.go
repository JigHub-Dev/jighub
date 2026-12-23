package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Con las versiones, sus archivos y los ajustes de los agentes salen solo los propios: nada de otra persona, ni el texto de un
// borrador, ni el de un proyecto que ya no se puede leer.
func TestDescargarMisDatosConMisVersiones(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if _, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ bot, owner string }{{"ana-bot", "ana"}, {"beto-bot", "beto"}} {
		e.sql(t, `INSERT INTO users (handle, display_name, kind, responsible_user_id) SELECT $1, $1, 'agent', id FROM users WHERE handle = $2`, c.bot, c.owner)
		e.sql(t, `INSERT INTO agent_trunks (agent_id, trunks) SELECT id, ARRAY['tronco-de-' || handle] FROM users WHERE handle = $1`, c.bot)
	}
	e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra')`)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'cerrado', 'cerrado', 'otra-cerrado', 'private' FROM organizations WHERE slug = 'otra'`)
	for _, v := range []struct{ project, tag, state, who, notes string }{
		{"jig", "v1", "published", "ana", "notas-de-ana"},
		{"jig", "v2", "published", "beto", "notas-de-beto"},
		{"jig", "v3", "draft", "ana", "borrador-con-texto"},
		{"cerrado", "v9", "published", "ana", "notas-de-un-proyecto-que-ya-no-lee"},
	} {
		e.sql(t, `INSERT INTO releases (project_id, tag, tx, title, notes_md, state, created_by, created_by_id)
			SELECT p.id, $2, 1, 'titulo-' || $2, $5, $3, u.handle, u.id FROM projects p, users u WHERE p.slug = $1 AND u.handle = $4`,
			v.project, v.tag, v.state, v.who, v.notes)
		e.sql(t, `INSERT INTO release_attachments (release_id, name, size, sha256, storage_key, uploaded_by, uploaded_by_id)
			SELECT r.id, 'binario-de-' || $2 || '-' || $1, 3, 'abc', 'clave-interna-' || $1, u.handle, u.id FROM releases r, users u
			WHERE r.tag = $1 AND u.handle = $2`, v.tag, v.who)
	}

	for _, c := range []struct {
		project, who, motive string
		tx                   int
	}{{"jig", "ana", "motivo-de-ana", 900}, {"jig", "beto", "motivo-de-beto", 901}, {"cerrado", "ana", "motivo-de-un-proyecto-cerrado", 902}} {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
			SELECT id, $2::bigint, $2::bigint - 1, 'land', 'un-carril', $3, '', '', 1, false, now() FROM projects WHERE slug = $1`, c.project, c.tx, c.motive)
		e.sql(t, `INSERT INTO change_authorship (project_id, trunk, tx, author_id, source)
			SELECT p.id, '', $2, u.id, 'jighub' FROM projects p, users u WHERE p.slug = $1 AND u.handle = $3`, c.project, c.tx, c.who)
	}
	for _, who := range []string{"ana", "beto"} {
		e.sql(t, `INSERT INTO security_reports (project_id, reporter_id, reporter_name, title, body, state_note)
			SELECT p.id, u.id, u.handle, 'fallo-de-' || u.handle, 'detalle-de-' || u.handle, 'respuesta-del-mantenedor'
			FROM projects p, users u WHERE p.slug = 'cerrado' AND u.handle = $1`, who)
		e.sql(t, `INSERT INTO security_report_messages (report_id, project_id, author_id, author_name, maintainer, body)
			SELECT r.id, r.project_id, r.reporter_id, r.reporter_name, false, 'mensaje-de-' || r.reporter_name
			FROM security_reports r WHERE r.reporter_name = $1`, who)
		e.sql(t, `INSERT INTO code_searches (user_id, query) SELECT id, 'busqueda-de-' || handle FROM users WHERE handle = $1`, who)
		e.sql(t, `INSERT INTO collections (slug, title, created_by) SELECT 'lista-de-' || handle, 'lista', id FROM users WHERE handle = $1`, who)
	}
	// La contestación de quien mantiene al reporte de ana es de otra persona.
	e.sql(t, `INSERT INTO security_report_messages (report_id, project_id, author_id, author_name, maintainer, body)
		SELECT r.id, r.project_id, u.id, u.handle, true, 'contestacion-de-quien-mantiene'
		FROM security_reports r, users u WHERE r.reporter_name = 'ana' AND u.handle = 'beto'`)
	e.sql(t, `INSERT INTO collection_items (collection_id, project_id, position)
		SELECT c.id, p.id, 1 FROM collections c, projects p WHERE c.slug = 'lista-de-ana' AND p.slug = 'cerrado'`)

	raw := expect(t, e.get(t, "/ajustes/datos/descargar"), 200, "fallo-de-ana", "detalle-de-ana", "mensaje-de-ana", "busqueda-de-ana",
		"lista-de-ana", "motivo-de-ana", "cambios_tuyos_que_entraron", "notas-de-ana", "titulo-v1", "binario-de-ana-v1", "tronco-de-ana-bot",
		"versiones_que_creaste", "exportacion_completa", "/ayuda/llevarse-todo")
	for _, mal := range []string{"fallo-de-beto", "detalle-de-beto", "mensaje-de-beto", "busqueda-de-beto", "lista-de-beto",
		"respuesta-del-mantenedor", "contestacion-de-quien-mantiene", "motivo-de-beto", "motivo-de-un-proyecto-cerrado", "notas-de-beto", "binario-de-beto-v2", "tronco-de-beto-bot", "borrador-con-texto", "titulo-v3",
		"notas-de-un-proyecto-que-ya-no-lee", "titulo-v9", "otra/cerrado", "clave-interna"} {
		if strings.Contains(raw, mal) {
			t.Errorf("el archivo no debe llevar %q", mal)
		}
	}
}

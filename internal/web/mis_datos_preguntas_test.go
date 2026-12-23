package web_test

import (
	"strings"
	"testing"
)

// Las preguntas de tus agentes y lo que contestaste salen en «tus datos»; lo que otra persona escribió, no.
func TestMisDatosLlevaPreguntasYRespuestasPropias(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `INSERT INTO users (handle, display_name) VALUES ('beto', 'Beto')`)
	e.sql(t, `INSERT INTO users (handle, display_name, kind, responsible_user_id) SELECT 'ana-bot', 'Bot', 'agent', id FROM users WHERE handle = 'ana'`)
	e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra')`)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'cerrado', 'cerrado', 'otra-cerrado', 'private' FROM organizations WHERE slug = 'otra'`)
	for _, q := range []struct{ project, asker, question, options, answeredBy, answer string }{
		{"jig", "ana-bot", "pregunta de mi agente", "{}", "beto", "respuesta que escribio beto"},
		{"jig", "beto", "pregunta que escribio beto", "{}", "ana", "respuesta de ana a beto"},
		{"cerrado", "beto", "otra pregunta de beto", "{opcion-de-beto,otra-opcion}", "ana", "opcion-de-beto"},
	} {
		e.sql(t, `INSERT INTO agent_questions (project_id, agent, asker, owner, question, options, state, answer, answered_by, expires_at, closed_at)
			SELECT p.id, 'un-agente', a.id, a.id, $3, $4::text[], 'answered', $5, r.id, now() + interval '1 day', now()
			FROM projects p, users a, users r WHERE p.slug = $1 AND a.handle = $2 AND r.handle = $6`,
			q.project, q.asker, q.question, q.options, q.answer, q.answeredBy)
	}
	raw := expect(t, e.get(t, "/ajustes/datos/descargar"), 200, "pregunta de mi agente", "respuesta de ana a beto", "un proyecto al que ya no tienes acceso")
	for _, mal := range []string{"respuesta que escribio beto", "pregunta que escribio beto", "otra pregunta de beto", "opcion-de-beto", "otra/cerrado"} {
		if strings.Contains(raw, mal) {
			t.Errorf("el archivo no debe llevar %q", mal)
		}
	}
	// Quien no preguntó ni respondió no las recibe.
	e.cookie = e.loginAs(t, "beto")
	raw = expect(t, e.get(t, "/ajustes/datos/descargar"), 200, "pregunta que escribio beto")
	for _, mal := range []string{"pregunta de mi agente", "respuesta de ana a beto"} {
		if strings.Contains(raw, mal) {
			t.Errorf("a beto no le llega %q", mal)
		}
	}
}

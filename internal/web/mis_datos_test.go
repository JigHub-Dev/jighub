package web_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// El archivo lleva lo propio y de los agentes, sin secretos ni lo que escribieron otras personas.
func TestDescargarMisDatos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	w := e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"portátil"}, "dias": {"30"}, "permiso": {"project.read"}, "alcance": {"todos"}})
	token := tokenRe.FindString(expect(t, w, 200))
	e.sql(t, `INSERT INTO users (handle, display_name, kind, responsible_user_id) SELECT 'ana-bot', 'Bot', 'agent', id FROM users WHERE handle = 'ana'`)
	for _, c := range []struct{ who, text string }{{"ana", "lo escribió ana"}, {"ana-bot", "lo escribió su agente"}, {"beto", "secreto de beto"}} {
		e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body)
			SELECT p.id, 'issue', '1', 'user', u.id, u.handle, $2 FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = $1`, c.who, c.text)
	}
	e.sql(t, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at) VALUES ($1, 'de beto', 'jh_pat_xx', '\x02', '{project.read}', now())`, beto.ID)

	expect(t, e.get(t, "/ajustes/datos"), 200, "Tus datos", "/ajustes/datos/descargar")
	res := e.get(t, "/ajustes/datos/descargar")
	raw := expect(t, res, 200, "lo escribió ana", "lo escribió su agente", "portátil", "equipo/jig", "ana-bot")
	if cd := res.Header().Get("Content-Disposition"); !strings.Contains(cd, "jighub-datos-ana.json") {
		t.Errorf("Content-Disposition=%q", cd)
	}
	for _, mal := range []string{token, "secreto de beto", "de beto", "token_hash", "secret_hash", "proyecto_id"} {
		if strings.Contains(raw, mal) {
			t.Errorf("el archivo no debe llevar %q", mal)
		}
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("no es JSON: %v", err)
	}
	if e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'account.exported'`) != 1 {
		t.Error("la descarga queda en la auditoría")
	}
}

func TestDescargarMisDatosPideConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.activarTOTP(t)
	e.cookie = e.sesionSinConfirmar(t, "ana")
	w := e.get(t, "/ajustes/datos/descargar")
	if w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "/ajustes/confirmar") {
		t.Fatalf("sin confirmar: %d %s", w.Code, w.Header().Get("Location"))
	}
}

// De un proyecto que ya no puede leer solo sale lo que escribió ella sin que nadie más lo tocara.
func TestDescargarMisDatosDeUnProyectoQueYaNoLee(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra')`)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'cerrado', 'cerrado', 'otra-cerrado', 'private' FROM organizations WHERE slug = 'otra'`)
	for _, c := range []struct{ role, body, edited string }{
		{"comment", "intacto de ana", "NULL"},
		{"comment", "tocado por beto", "now()"},
		{"description", "descripcion reescrita", "now()"},
	} {
		e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_id, author_name, body, anchor_path, anchor_side, anchor_line, edited_at)
			SELECT p.id, 'issue', '1', $1, 'user', u.id, u.handle, $2, CASE WHEN $1 = 'comment' THEN 'ruta/reservada.go' END,
				CASE WHEN $1 = 'comment' THEN 'new' END, CASE WHEN $1 = 'comment' THEN 7 END, `+c.edited+`
			FROM projects p, users u WHERE p.slug = 'cerrado' AND u.handle = 'ana'`, c.role, c.body)
	}
	e.sql(t, `INSERT INTO conv_revisions (comment_id, rev, body, action, by_name) SELECT id, 1, 'x', 'edit', 'beto' FROM conv_comments WHERE body = 'tocado por beto'`)
	e.sql(t, `INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name)
		SELECT p.id, 1, 'titulo cambiado luego', 'user', u.id, u.handle FROM projects p, users u WHERE p.slug = 'cerrado' AND u.handle = 'ana'`)

	raw := expect(t, e.get(t, "/ajustes/datos/descargar"), 200, "intacto de ana", "un proyecto al que ya no tienes acceso")
	for _, mal := range []string{"tocado por beto", "descripcion reescrita", "titulo cambiado luego", "ruta/reservada.go", "otra/cerrado", "solo_tuyo"} {
		if strings.Contains(raw, mal) {
			t.Errorf("el archivo no debe llevar %q", mal)
		}
	}
}

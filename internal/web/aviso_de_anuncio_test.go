package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Un anuncio avisa a quien observa el proyecto con «todo»; una discusión corriente, no.
func TestAvisoDeAnuncio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	mira := e.addUser(t, "mira", "reader", false)
	e.sql(t, `INSERT INTO project_subscriptions (user_id, project_id, level, explicit) VALUES ($1, $3, 'todo', true), ($2, $3, 'excepciones', true)`, luis.ID, mira.ID, p)
	e.cookie = ana
	const notices = `SELECT count(*) FROM conv_notices n JOIN users u ON u.id = n.recipient_user_id WHERE u.handle = $1 AND n.kind = 'announcement'`

	open := func(categoria, titulo string) {
		t.Helper()
		if w := e.post(t, "/equipo/jig/discusiones", url.Values{"categoria": {categoria}, "titulo": {titulo}, "texto": {"Texto."}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("abrir: %d %s", w.Code, body(w))
		}
	}
	open("general", "Charla")
	if n := e.cuenta(t, notices, "luis"); n != 0 {
		t.Fatalf("una discusión corriente avisó: %d", n)
	}
	open("anuncios", "Sale la primera versión")
	if n := e.cuenta(t, notices, "luis"); n != 1 {
		t.Fatalf("quien observa todo: %d", n)
	}
	if n := e.cuenta(t, notices, "mira"); n != 0 {
		t.Fatalf("quien observa solo lo importante: %d", n)
	}
	if n := e.cuenta(t, notices, "ana"); n != 0 {
		t.Fatalf("quien publica: %d", n)
	}
}

// Seguir a una organización no avisa; quien además pide sus anuncios recibe el aviso, y solo si puede leer el proyecto.
func TestAvisoDeAnuncioAQuienSigueLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	mira := e.addUser(t, "mira", "reader", false)
	e.sql(t, `INSERT INTO org_discussions (org_id, project_id) SELECT org_id, id FROM projects WHERE id = $1`, p)
	e.sql(t, `INSERT INTO follows (follower_id, followee_org_id, announcements) SELECT $1, org_id, true FROM projects WHERE id = $2`, luis.ID, p)
	e.sql(t, `INSERT INTO follows (follower_id, followee_org_id) SELECT $1, org_id FROM projects WHERE id = $2`, mira.ID, p)
	// Quien además observa con «todo» recibe uno, no dos.
	e.sql(t, `INSERT INTO project_subscriptions (user_id, project_id, level, explicit) VALUES ($1, $2, 'todo', true)`, luis.ID, p)
	e.cookie = ana
	const notices = `SELECT count(*) FROM conv_notices n JOIN users u ON u.id = n.recipient_user_id WHERE u.handle = $1 AND n.kind = 'announcement'`

	if w := e.post(t, "/equipo/jig/discusiones", url.Values{"categoria": {"anuncios"}, "titulo": {"Novedad"}, "texto": {"Texto."}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %s", w.Code, body(w))
	}
	if n := e.cuenta(t, notices, "luis"); n != 1 {
		t.Fatalf("quien pidió los anuncios: %d", n)
	}
	if n := e.cuenta(t, notices, "mira"); n != 0 {
		t.Fatalf("quien solo la sigue: %d", n)
	}
}

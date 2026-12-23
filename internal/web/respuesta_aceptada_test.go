package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Marcar una respuesta avisa a quien la escribió, una sola vez; no a quien marca la suya.
func TestAvisoDeRespuestaAceptada(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	e.sessionFor(t, luis.ID) // una sola vez: la sesión de prueba tiene un token fijo por cuenta
	deLuis := e.cookie
	e.cookie = ana
	const base = "/equipo/jig/discusiones/1"
	const notices = `SELECT count(*) FROM conv_notices n JOIN users u ON u.id = n.recipient_user_id WHERE u.handle = $1 AND n.kind = 'answer_accepted'`

	if w := e.post(t, "/equipo/jig/discusiones", url.Values{"categoria": {"preguntas"}, "titulo": {"¿Cómo se prueba?"}, "texto": {"Quiero correr las pruebas."}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %s", w.Code, body(w))
	}
	e.cookie = deLuis
	if w := e.post(t, base+"/comentarios", url.Values{"body": {"Con jig test."}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("responder: %d %s", w.Code, body(w))
	}
	var answer string
	if err := e.pool(t).QueryRow(t.Context(), `SELECT id::text FROM conv_comments WHERE body = 'Con jig test.'`).Scan(&answer); err != nil {
		t.Fatal(err)
	}
	e.cookie = ana
	mark := func(form url.Values) {
		t.Helper()
		if w := e.post(t, base+"/respuesta", form, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("marcar: %d %s", w.Code, body(w))
		}
	}
	for range 2 { // quitarla y volver a ponerla no avisa otra vez
		mark(url.Values{"comentario": {answer}})
		mark(url.Values{"quitar": {"1"}})
	}
	if n := e.cuenta(t, notices, "luis"); n != 1 {
		t.Fatalf("avisos a quien respondió: %d", n)
	}
	if n := e.cuenta(t, notices, "ana"); n != 0 {
		t.Fatalf("avisos a quien marcó: %d", n)
	}
	e.cookie = deLuis
	expect(t, e.get(t, "/para-mirar"), 200, "aceptó tu respuesta en")
}

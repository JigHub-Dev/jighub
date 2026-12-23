package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// El botón «Avisarme de cada comentario» de la ficha: lo enciende y «Solo lo importante» lo apaga.
func TestIssueEveryCommentWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	if w := e.post(t, base, url.Values{"titulo": {"Con ruido"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	if b := body(e.get(t, base+"/1")); !strings.Contains(b, "Avisarme de cada comentario") {
		t.Fatal("la ficha no ofrece cada comentario")
	}
	for accion, want := range map[string]string{"todo": "te avisamos de cada comentario", "suscribir": "Avisarme de cada comentario"} {
		if w := e.post(t, base+"/1/suscripcion", url.Values{"accion": {"todo"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("todo: %d", w.Code)
		}
		if w := e.post(t, base+"/1/suscripcion", url.Values{"accion": {accion}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", accion, w.Code)
		}
		if b := body(e.get(t, base+"/1")); !strings.Contains(b, want) {
			t.Fatalf("%s: falta %q", accion, want)
		}
	}
}

// El aviso de un comentario llega a quien sigue el issue y lo pidió; quien solo lo sigue no lo recibe.
func TestIssueEveryCommentNotice(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	e.sessionFor(t, luis.ID)
	deLuis := e.cookie
	e.cookie = ana
	const base = "/equipo/jig/issues"
	const notices = `SELECT count(*) FROM conv_notices n JOIN users u ON u.id = n.recipient_user_id WHERE u.handle = 'luis' AND n.kind = 'follow_discussion' AND n.subject_kind = 'issue'`
	if w := e.post(t, base, url.Values{"titulo": {"Con ruido"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	follow := func(accion string) {
		t.Helper()
		e.cookie = deLuis
		if w := e.post(t, base+"/1/suscripcion", url.Values{"accion": {accion}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", accion, w.Code)
		}
	}
	comment := func(text string) {
		t.Helper()
		e.cookie = ana
		if w := e.post(t, base+"/1/comentarios", url.Values{"body": {text}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("comentar: %d %s", w.Code, body(w))
		}
	}
	follow("suscribir")
	comment("Primera.")
	if n := e.cuenta(t, notices); n != 0 {
		t.Fatalf("solo seguirlo no avisa de comentarios: %d", n)
	}
	follow("todo")
	comment("Segunda.")
	comment("Tercera.")
	if n := e.cuenta(t, notices); n != 1 {
		t.Fatalf("un aviso sin leer por issue: %d", n)
	}
}

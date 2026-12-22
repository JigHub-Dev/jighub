package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMisSuscripciones(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "contributor", false)
	const page, title = "/avisos/suscripciones", "Asunto reservado del equipo"

	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {title}, "body": {"cuerpo"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir el issue: %d %s", w.Code, body(w))
	}
	e.sql(t, `INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason) VALUES ($1, 'issue', '1', $2, 'subscribed', 'comment')`, p, luis.ID)
	ref := url.Values{"s": {p.String() + "|issue|1"}}
	do := func(action string) int {
		t.Helper()
		return e.post(t, page, url.Values{"accion": {action}, "s": ref["s"]}, nil).Code
	}
	const rows = `SELECT count(*) FROM conv_subscriptions c JOIN users u ON u.id = c.user_id WHERE u.handle = $1 AND c.state = $2`

	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Error("sin sesión se ve la lista")
	}

	e.sessionFor(t, luis.ID)
	if html := body(e.get(t, page)); !strings.Contains(html, title) || !strings.Contains(html, "Comentaste") {
		t.Errorf("luis no ve lo que sigue: %s", html)
	}
	if html := body(e.get(t, page+"?motivo=assigned")); strings.Contains(html, title) {
		t.Error("el filtro por motivo no acota")
	}
	if code := do("silenciar"); code != http.StatusSeeOther {
		t.Fatalf("silenciar: %d", code)
	}
	if n := e.cuenta(t, rows, "luis", "muted"); n != 1 {
		t.Errorf("silenciadas de luis: %d", n)
	}
	if n := e.cuenta(t, rows, "ana", "subscribed"); n != 1 {
		t.Errorf("luis cambió la suscripción de ana: %d", n)
	}
	many := url.Values{"accion": {"quitar"}}
	for range 101 {
		many.Add("s", ref.Get("s"))
	}
	if w := e.post(t, page, many, nil); w.Code != http.StatusBadRequest {
		t.Errorf("más de 100 de golpe: %d", w.Code)
	}

	// Al perder el acceso no sale título ni proyecto, y se puede limpiar sin tocar lo de nadie más.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p)
	html := body(e.get(t, page))
	if strings.Contains(html, title) || strings.Contains(html, "equipo/jig") {
		t.Errorf("sale algo de un proyecto que ya no lee: %s", html)
	}
	if !strings.Contains(html, "1 suscripción en un proyecto que ahora no puedes leer") {
		t.Errorf("no dice que queda una: %s", html)
	}
	if code := do("limpiar"); code != http.StatusSeeOther {
		t.Fatalf("limpiar: %d", code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM conv_subscriptions WHERE user_id = $1`, luis.ID); n != 0 {
		t.Errorf("quedaron filas de luis: %d", n)
	}

	// Dejar de seguir lo propio.
	e.cookie = ana
	if code := do("quitar"); code != http.StatusSeeOther {
		t.Fatalf("quitar: %d", code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM conv_subscriptions`); n != 0 {
		t.Errorf("quedaron filas: %d", n)
	}
}

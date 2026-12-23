package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMisSuscripcionesProyectos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "contributor", false)
	const page = "/avisos/suscripciones/proyectos"
	e.sql(t, `INSERT INTO project_subscriptions (user_id, project_id, level, explicit) VALUES ($1, $2, 'excepciones', true)`, luis.ID, p)
	e.sql(t, `INSERT INTO project_subscriptions (user_id, project_id, level, explicit) SELECT id, $1, 'excepciones', true FROM users WHERE handle = 'ana'`, p)
	do := func(action, level string) int {
		t.Helper()
		return e.post(t, page, url.Values{"accion": {action}, "nivel": {level}, "p": {p.String()}}, nil).Code
	}
	const rows = `SELECT count(*) FROM project_subscriptions s JOIN users u ON u.id = s.user_id WHERE u.handle = $1 AND s.level = $2 AND s.explicit = $3`

	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Error("sin sesión se ve la lista")
	}

	e.sessionFor(t, luis.ID)
	e.sql(t, `INSERT INTO release_watches (project_id, user_id, marker, tx) VALUES ($1, $2, '', 0), ($1, $2, 'produccion', 1)`, p, luis.ID)
	if html := body(e.get(t, page)); !strings.Contains(html, "equipo/jig") || !strings.Contains(html, "Nivel: Solo lo importante") {
		t.Errorf("luis no ve lo que observa: %s", html)
	} else if !strings.Contains(html, "versiones nuevas, @produccion") {
		t.Errorf("luis no ve las versiones que vigila: %s", html)
	}
	if code := do("nivel", "todo"); code != http.StatusSeeOther {
		t.Fatalf("cambiar nivel: %d", code)
	}
	if n := e.cuenta(t, rows, "luis", "todo", true); n != 1 {
		t.Errorf("el nivel de luis no cambió: %d", n)
	}
	if n := e.cuenta(t, rows, "ana", "excepciones", true); n != 1 {
		t.Errorf("luis cambió lo de ana: %d", n)
	}
	do("nivel", "a veces")
	if n := e.cuenta(t, rows, "luis", "todo", true); n != 1 {
		t.Errorf("un nivel desconocido cambió algo: %d", n)
	}
	many := url.Values{"accion": {"dejar"}}
	for range 101 {
		many.Add("p", p.String())
	}
	if w := e.post(t, page, many, nil); w.Code != http.StatusBadRequest {
		t.Errorf("más de 100 de golpe: %d", w.Code)
	}

	// Al perder el acceso no sale el nombre, el nivel no se cambia y se puede limpiar sin tocar lo de nadie más.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p)
	html := body(e.get(t, page))
	if strings.Contains(html, "equipo/jig") {
		t.Errorf("sale el nombre de un proyecto que ya no lee: %s", html)
	}
	if !strings.Contains(html, "Observas 1 proyecto que ahora no puedes leer") {
		t.Errorf("no dice que queda uno: %s", html)
	}
	do("nivel", "silencio")
	if n := e.cuenta(t, rows, "luis", "todo", true); n != 1 {
		t.Errorf("cambió el nivel de lo que no lee: %d", n)
	}
	if code := do("limpiar", ""); code != http.StatusSeeOther {
		t.Fatalf("limpiar: %d", code)
	}
	if n := e.cuenta(t, rows, "luis", "todo", false); n != 1 {
		t.Errorf("luis sigue observando: %d", n)
	}
	if n := e.cuenta(t, rows, "ana", "excepciones", true); n != 1 {
		t.Errorf("limpiar tocó lo de ana: %d", n)
	}

	// Dejar de observar lo propio.
	e.cookie = ana
	if code := do("dejar", ""); code != http.StatusSeeOther {
		t.Fatalf("dejar: %d", code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM project_subscriptions WHERE explicit`); n != 0 {
		t.Errorf("quedaron observados: %d", n)
	}
}

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Seguir y silenciar una discusión: avisa a quien la sigue, no a quien la silenció ni a quien ya no puede verla.
func TestDiscusionSeguirYSilenciar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	e.sessionFor(t, luis.ID) // una sola vez: la sesión de prueba tiene un token fijo por cuenta
	deLuis := e.cookie
	e.cookie = ana
	const base, title = "/equipo/jig/discusiones/1", "Cómo cortamos las versiones"
	const notices = `SELECT count(*) FROM conv_notices n JOIN users u ON u.id = n.recipient_user_id WHERE u.handle = 'luis' AND n.kind = 'follow_discussion'`
	const state = `SELECT count(*) FROM conv_subscriptions c JOIN users u ON u.id = c.user_id WHERE u.handle = $1 AND c.subject_kind = 'discussion' AND c.state = $2`

	if w := e.post(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {title}, "texto": {"Propongo una al mes."}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %s", w.Code, body(w))
	}
	if n := e.cuenta(t, state, "ana", "subscribed"); n != 1 {
		t.Fatalf("quien abre la sigue: %d", n)
	}
	comment := func(text string) {
		t.Helper()
		e.cookie = ana
		if w := e.post(t, base+"/comentarios", url.Values{"body": {text}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("comentar: %d %s", w.Code, body(w))
		}
		e.sql(t, `UPDATE conv_notices SET read_at = now() WHERE read_at IS NULL AND recipient_user_id <> $1`, luis.ID)
	}
	follow := func(action string) int {
		t.Helper()
		e.cookie = deLuis
		return e.post(t, base+"/suscripcion", url.Values{"accion": {action}}, nil).Code
	}

	// Sin seguirla no le llega nada.
	comment("Primera.")
	if n := e.cuenta(t, notices); n != 0 {
		t.Fatalf("sin seguirla: %d", n)
	}
	if code := follow("suscribir"); code != http.StatusSeeOther {
		t.Fatalf("seguir: %d", code)
	}
	if html := body(e.get(t, base)); !strings.Contains(html, `id="avisos"`) || !strings.Contains(html, "Sigues esta discusión") || !strings.Contains(html, "porque pediste seguirla") {
		t.Fatal("la ficha no dice que la sigue y por qué")
	}
	// Dos comentarios sin leer son un solo aviso.
	comment("Segunda.")
	comment("Tercera.")
	if n := e.cuenta(t, notices); n != 1 {
		t.Fatalf("siguiéndola: %d", n)
	}
	e.sql(t, `UPDATE conv_notices SET read_at = now()`)

	// Silenciada no avisa, y comentar no revive el silencio.
	if code := follow("silenciar"); code != http.StatusSeeOther {
		t.Fatalf("silenciar: %d", code)
	}
	if html := body(e.get(t, base)); !strings.Contains(html, "La silenciaste") {
		t.Fatal("la ficha no dice que la silenció")
	}
	if w := e.post(t, base+"/comentarios", url.Values{"body": {"Opino."}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("comentar silenciada: %d %s", w.Code, body(w))
	}
	if n := e.cuenta(t, state, "luis", "muted"); n != 1 {
		t.Fatalf("comentar quitó el silencio: %d", n)
	}
	comment("Cuarta.")
	if n := e.cuenta(t, notices); n != 1 {
		t.Fatalf("silenciada avisó: %d", n)
	}
	e.cookie = deLuis
	if html := body(e.get(t, "/avisos/suscripciones")); !strings.Contains(html, title) {
		t.Fatal("no sale en «Mis suscripciones»")
	}

	// Oculta: ni sale en la lista ni se puede seguir.
	e.sql(t, `UPDATE discussions SET hidden = true WHERE project_id = $1`, p)
	if html := body(e.get(t, "/avisos/suscripciones")); strings.Contains(html, "discusión #1") {
		t.Fatal("una oculta sale en la lista")
	}
	if code := follow("suscribir"); code != http.StatusNotFound {
		t.Fatalf("seguir una oculta: %d", code)
	}
	e.sql(t, `UPDATE discussions SET hidden = false WHERE project_id = $1`, p)

	// Sin acceso no avisa ni se puede seguir.
	if code := follow("suscribir"); code != http.StatusSeeOther {
		t.Fatalf("volver a seguir: %d", code)
	}
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p)
	comment("Quinta.")
	if n := e.cuenta(t, notices); n != 1 {
		t.Fatalf("avisó a quien ya no la ve: %d", n)
	}
	if code := follow("silenciar"); code != http.StatusNotFound {
		t.Fatalf("silenciar sin acceso: %d", code)
	}
}

// «Mis suscripciones» enseña las categorías y etiquetas seguidas y deja quitarlas.
func TestMisSuscripcionesCategoriasYEtiquetas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	p := proyectoJig(t, e)
	if w := e.post(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Para crear las categorías"}, "texto": {"texto"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %s", w.Code, body(w))
	}
	e.sql(t, `INSERT INTO discussion_follows (project_id, user_id, category_id)
		SELECT c.project_id, u.id, c.id FROM discussion_categories c, users u WHERE c.project_id = $1 AND c.slug = 'general' AND u.handle = 'ana'`, p)
	if html := body(e.get(t, "/avisos/suscripciones")); !strings.Contains(html, "Categorías y etiquetas de discusión que sigues") ||
		!strings.Contains(html, "/equipo/jig/discusiones?categoria=general") {
		t.Fatal("no sale la categoría que sigue")
	}
	var value string
	if err := e.pl.QueryRow(t.Context(), `SELECT project_id::text || '|category|' || category_id::text FROM discussion_follows`).Scan(&value); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, "/avisos/suscripciones", url.Values{"accion": {"dejar-temas"}, "t": {value}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("dejar: %d %s", w.Code, body(w))
	}
	if n := e.cuenta(t, `SELECT count(*) FROM discussion_follows`); n != 0 {
		t.Fatalf("la categoría sigue seguida: %d", n)
	}
}

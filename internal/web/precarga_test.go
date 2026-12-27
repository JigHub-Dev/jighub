package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

var comoPrecarga = map[string]string{"HX-Request": "true", "HX-Boosted": "true", "Jh-Precarga": "1"}

func TestLaPrecargaNoCuentaHastaQueSeUsa(t *testing.T) {
	m := newModEnv(t, withTraffic)
	m.owner.get(t, "/equipo/jig/issues") // la primera apertura prepara cosas del proyecto
	visitas := func() int {
		m.srv.FlushTraffic(t.Context())
		return trafficCount(t, m.env, `SELECT coalesce(sum(views), 0)::int FROM traffic_days`)
	}
	antes := visitas()
	w := m.owner.open(t, "/equipo/jig/issues", comoPrecarga)
	clave := w.Header().Get("Jh-Visita")
	if w.Code != http.StatusOK || clave == "" || !strings.Contains(body(w), "</html>") {
		t.Fatalf("precarga: %d, visita %q", w.Code, clave)
	}
	if n := visitas() - antes; n != 0 {
		t.Fatalf("precargar contó %d visitas", n)
	}
	usa := func() int {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/precarga/usada", strings.NewReader(url.Values{"v": {clave}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://localhost:8080")
		rec := httptest.NewRecorder()
		m.h.ServeHTTP(rec, r)
		return rec.Code
	}
	for range 2 { // la segunda no suma
		if code := usa(); code != http.StatusNoContent {
			t.Fatalf("usada: %d", code)
		}
	}
	if n := visitas() - antes; n != 1 {
		t.Errorf("visitas tras usarla: %d, quiero 1", n)
	}
}

func TestLaPrecargaNoMarcaNada(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `INSERT INTO notifications (user_id, kind, urgency, title) SELECT id, 'x', 'inmediata', 'aviso por ver' FROM users WHERE handle = 'ana'`)
	var id string
	if err := e.pl.QueryRow(t.Context(), `SELECT 'a' || id FROM notifications WHERE title = 'aviso por ver'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	nuevas := func() int { return e.cuenta(t, `SELECT count(*) FROM notifications WHERE state = 'nueva'`) }

	// Abrir un aviso lo marca como visto: la precarga sale sin marcarlo y el HEAD de quien la usa lo marca.
	usar := func(p string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodHead, "http://localhost:8080"+p, nil)
		r.Header.Set("HX-Request", "true")
		r.Header.Set("HX-Boosted", "true")
		r.AddCookie(e.cookie)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		if rec.Code != http.StatusOK {
			t.Fatalf("HEAD %s: %d", p, rec.Code)
		}
	}
	w := e.open(t, "/avisos?n="+id, comoPrecarga)
	if w.Code != http.StatusOK || w.Header().Get("Jh-Al-Usar") == "" || !strings.Contains(body(w), "aviso por ver") {
		t.Fatalf("precarga de un aviso: %d, al usar %q", w.Code, w.Header().Get("Jh-Al-Usar"))
	}
	if n := nuevas(); n != 1 {
		t.Fatalf("la precarga lo marcó como visto")
	}
	usar("/avisos?n=" + id)
	if n := nuevas(); n != 0 {
		t.Errorf("al usarla sí se marca: quedan %d", n)
	}

	// Lo mismo con «lo nuevo desde tu última visita» de una conversación.
	visitadas := func() int { return e.cuenta(t, `SELECT count(*) FROM conversation_visits`) }
	e.get(t, "/equipo/jig/issues")
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"para precargar"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear el issue: %d", w.Code)
	}
	e.get(t, "/equipo/jig/issues/1") // la primera apertura de todas siembra las categorías de discusión
	e.sql(t, `DELETE FROM conversation_visits`)
	w = e.open(t, "/equipo/jig/issues/1", comoPrecarga)
	if w.Code != http.StatusOK || w.Header().Get("Jh-Al-Usar") == "" || visitadas() != 0 {
		t.Fatalf("precarga de un issue: %d, al usar %q, %d visitas apuntadas", w.Code, w.Header().Get("Jh-Al-Usar"), visitadas())
	}
	usar("/equipo/jig/issues/1")
	if n := visitadas(); n != 1 {
		t.Errorf("al usarla se apunta la visita: %d", n)
	}

	// Si las páginas de todos los días escribieran algo al abrirse, la precarga no serviría de nada.
	for _, p := range []string{"/", "/equipo", "/equipo/jig/", "/equipo/jig/arbol/", "/equipo/jig/historia", "/equipo/jig/issues", "/equipo/jig/cambio/1", "/equipo/jig/propuestas", "/equipo/jig/discusiones", "/equipo/jig/wiki", "/avisos"} {
		e.get(t, p) // la primera apertura prepara cosas del proyecto (el índice del historial, las etiquetas)
		if w := e.open(t, p, comoPrecarga); w.Code != http.StatusOK {
			t.Errorf("%s no se puede precargar: %d", p, w.Code)
		}
	}
	// Sin hx-boost o con ahorro de datos no se adelanta nada.
	for _, h := range []map[string]string{{"Jh-Precarga": "1"}, {"Jh-Precarga": "1", "HX-Request": "true", "HX-Boosted": "true", "Save-Data": "on"}} {
		if w := e.open(t, "/equipo/jig/issues", h); w.Code != http.StatusNoContent {
			t.Errorf("%v: %d", h, w.Code)
		}
	}
}

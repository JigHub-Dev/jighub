package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestFeedParaEmpezarDeUnProyecto(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	seedExplore(t, e)
	e.login(t)
	e.get(t, "/equipo/jig/etiquetas") // la organización recibe su juego de etiquetas la primera vez
	label := func(name string) string {
		var id string
		if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM labels WHERE name = $1 AND project_id IS NULL LIMIT 1`, name).Scan(&id); err != nil {
			t.Fatalf("la etiqueta %q: %v", name, err)
		}
		return id
	}
	for _, it := range []struct{ title, label string }{{"Corregir <b> & tilde", label("buen primer cambio")}, {"Renombrar una funcion", label("apto para agentes")}} {
		if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {it.title}, "body": {"Detalle."}, "etiqueta": {it.label}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("abrir issue: %d", w.Code)
		}
	}
	anon := &env{h: e.h, q: e.q}
	w := anon.get(t, "/equipo/jig/para-empezar.atom")
	b := expect(t, w, 200, "<feed", "Corregir &lt;b&gt; &amp; tilde", "/equipo/jig/issues/1", "buen primer cambio")
	if strings.Contains(b, "Renombrar") || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/atom+xml") {
		t.Errorf("el feed de personas: %s", b)
	}
	expect(t, anon.get(t, "/equipo/jig/para-empezar.atom?para=agentes"), 200, "Renombrar una funcion", "/equipo/jig/issues/2")
	expect(t, anon.get(t, "/equipo/jig/contribuir"), 200, "/equipo/jig/para-empezar.atom")
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET issues_off = true WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	expect(t, anon.get(t, "/equipo/jig/para-empezar.atom"), 404)
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET issues_off = false, visibility = 'private' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	expect(t, anon.get(t, "/equipo/jig/para-empezar.atom"), 404)
	expect(t, e.get(t, "/equipo/jig/para-empezar.atom"), 404) // ni a quien lo mantiene: es un feed sin cuenta
}

func TestFeedDeLoVerificado(t *testing.T) {
	e := newEnv(t) // @1 está en verde; @2 se revirtió con @3
	seedExplore(t, e)
	b := expect(t, e.get(t, "/equipo/jig/tronco.atom?verificado=1"), 200, "Actividad verificada de equipo/jig", "/equipo/jig/cambio/1", "verificado=1")
	for _, no := range []string{"/equipo/jig/cambio/2", "/equipo/jig/cambio/3"} {
		if strings.Contains(b, no) {
			t.Errorf("no está verificado: %s", no)
		}
	}
	expect(t, e.get(t, "/equipo/jig/tronco"), 200, "/equipo/jig/tronco.atom?verificado=1")
}

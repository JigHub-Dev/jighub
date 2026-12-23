package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestInsigniasDeVersionYTareas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	seedExplore(t, e)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	const base = "/equipo/jig/insignia/"
	w := anon.get(t, base+"version.svg")
	expect(t, w, 200, "<title>versión: sin publicar</title>")
	if h := w.Header(); h.Get("Content-Type") != "image/svg+xml; charset=utf-8" || h.Get("Cross-Origin-Resource-Policy") != "cross-origin" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("cabeceras: %v", h)
	}
	expect(t, anon.get(t, base+"tareas.svg"), 200, "<title>para empezar: ninguna ahora</title>")

	if w := e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v1.2"}, "cambio": {"1"}, "accion": {"publicar"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d", w.Code)
	}
	e.get(t, "/equipo/jig/etiquetas")
	var label string
	if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM labels WHERE name = 'apto para agentes' AND project_id IS NULL LIMIT 1`).Scan(&label); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Renombrar"}, "body": {"Detalle."}, "etiqueta": {label}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir issue: %d", w.Code)
	}
	expect(t, anon.get(t, base+"version.svg"), 200, "<title>versión: v1.2</title>")
	expect(t, anon.get(t, base+"tareas.svg?para=agentes"), 200, "<title>para agentes: 1 tarea</title>")

	// Ajustes enseña el texto para copiar de las tres.
	expect(t, e.get(t, "/equipo/jig/ajustes"), 200, "/equipo/jig/insignia/verde.svg)", "/equipo/jig/insignia/version.svg)", "/equipo/jig/insignia/tareas.svg)")

	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET issues_off = true WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	expect(t, anon.get(t, base+"tareas.svg"), 404)
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"version.svg", "tareas.svg"} {
		expect(t, anon.get(t, base+f), 404)
		expect(t, e.get(t, base+f), 404) // ni con sesión de dueño
	}
}

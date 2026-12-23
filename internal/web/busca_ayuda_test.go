package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// «Busca ayuda» sale en la galería y en la página de la organización mientras haya tareas libres, y se va sola.
func TestBuscaAyudaEnElInicioYEnLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	seedExplore(t, e)
	e.login(t)
	e.get(t, "/equipo/jig/etiquetas") // la organización recibe su juego de etiquetas
	var label string
	if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM labels WHERE name = 'apto para agentes' AND project_id IS NULL LIMIT 1`).Scan(&label); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	for _, path := range []string{"/", "/equipo"} {
		if strings.Contains(anon.get(t, path).Body.String(), "Busca ayuda") {
			t.Errorf("%s: sin tareas libres no hay señal", path)
		}
	}
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Una tarea"}, "body": {"Detalle."}, "etiqueta": {label}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir issue: %d %.300s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/", "/equipo"} {
		expect(t, anon.get(t, path), http.StatusOK, "Busca ayuda", "1 tarea libre para empezar", `href="/equipo/jig/contribuir"`)
	}
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	for _, path := range []string{"/", "/equipo"} {
		if strings.Contains(anon.get(t, path).Body.String(), "Busca ayuda") {
			t.Errorf("%s: lo privado no sale", path)
		}
	}
}

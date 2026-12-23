package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// La lista se acota por tarea, estado, quién la lanzó y @N.
func TestTareasHistorialFiltra(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	run := r.lanzar(r.ana, "revisar")
	r.acaba(run, 0)
	for _, q := range []url.Values{{}, {"tarea": {"revisar"}}, {"estado": {"ok"}}, {"quien": {"@ana"}}, {"cambio": {"@3"}}} {
		expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones?"+q.Encode()), 200, run.ID.String())
	}
	for _, q := range []url.Values{{"tarea": {"otra"}}, {"estado": {"failed"}}, {"quien": {"bea"}}, {"cambio": {"4"}}} {
		unseen(t, expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones?"+q.Encode()), 200, "cumple el filtro"), run.ID.String())
	}
	expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones?cambio=x"), 200, "número de cambio")
}

// La insignia de una tarea solo existe en un proyecto público y para una tarea declarada, y no dice más que su nombre y el
// resultado: ni el @N.
func TestTareasInsignia(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	const path = "/equipo/jig/insignia/tarea/revisar.svg"
	oculto := r.get(t, path)
	noHay := body(oculto) // body solo se puede leer una vez
	if oculto.Code != http.StatusNotFound {
		t.Fatalf("un proyecto que no es público enseña su insignia: %d", oculto.Code)
	}
	if _, err := r.q.SetProjectVisibility(r.ctx, store.SetProjectVisibilityParams{ID: r.proj.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	r.reload()
	expect(t, r.get(t, path), 200, "<title>revisar: sin ejecuciones</title>")
	run := r.lanzar(r.ana, "revisar")
	r.acaba(run, 1)
	w := r.get(t, path)
	b := expect(t, w, 200, "<title>revisar: falló</title>")
	unseen(t, strings.ReplaceAll(b, "Verdana", ""), "@3", "ana", "href", run.ID.String()) // «Verdana» lleva «ana» dentro
	if v := w.Header().Get("Last-Modified"); v != "" {
		t.Errorf("Last-Modified: %s", v)
	}
	// Una tarea que no existe responde como la de un proyecto que no se ve: mismo cuerpo y mismas cabeceras.
	for _, bad := range []string{"/equipo/jig/insignia/tarea/inventada.svg", "/equipo/jig/insignia/tarea/revisar", "/equipo/jig/insignia/tarea/a%20b.svg", "/equipo/no-existe/insignia/tarea/revisar.svg"} {
		got := r.get(t, bad)
		if b := body(got); got.Code != http.StatusNotFound || b != noHay {
			t.Errorf("%s: %d %q", bad, got.Code, b)
		}
		for _, h := range []string{"Cache-Control", "Content-Type", "ETag", "Cross-Origin-Resource-Policy"} {
			if got.Header().Get(h) != oculto.Header().Get(h) {
				t.Errorf("%s: %s %q, y oculto %q", bad, h, got.Header().Get(h), oculto.Header().Get(h))
			}
		}
	}
}

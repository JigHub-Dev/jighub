package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

// «¿Por qué?» se abre desde la vista del archivo, es un fragmento (sin htmx lleva al archivo) y pide lo mismo que el archivo:
// quien no puede leer el proyecto no recibe nada.
func TestPorqueDesdeElArchivo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.blame = []any{map[string]any{"from": 1, "to": 3, "tx": 1, "agent": "bea", "motive": "m", "time_unix_ms": 0}}
	lastJigd.files = map[string]string{"a.go": "package a\n\nfunc A() {}\n"}
	lastJigd.mu.Unlock()
	const file, panel = "/equipo/jig/archivo/a.go", "/equipo/jig/porque/a.go"
	if page := body(e.get(t, file)); !strings.Contains(page, "data-porque-abrir") || !strings.Contains(page, `id="porque"`) || !strings.Contains(page, "/static/porque-") {
		t.Fatal("la vista del archivo no ofrece «¿Por qué?»")
	}
	got := e.clickGet(t, panel+"?lineas=1")
	if page := body(got); got.Code != http.StatusOK || !strings.Contains(page, "¿Por qué esto es así?") || !strings.Contains(page, "porque-objetivo") {
		t.Fatalf("panel: %d %q", got.Code, page)
	}
	if w := e.get(t, panel); w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "?porque=1") {
		t.Errorf("sin htmx: %d %q", w.Code, w.Header().Get("Location"))
	}
	if page := body(e.clickGet(t, panel+"?lineas=99999")); !strings.Contains(page, `role="alert"`) {
		t.Errorf("líneas que no están: %q", page)
	}
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	if w := e.clickGet(t, panel); w.Code == http.StatusOK || strings.Contains(body(w), "porque-fuente") {
		t.Errorf("privado, sin sesión: %d", w.Code)
	}
}

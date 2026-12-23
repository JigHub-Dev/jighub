package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Apagada por omisión; la enciende y la apaga quien es dueño; sin sesión, sin serlo o en el proyecto de otro, no.
func TestImagenDelGasto(t *testing.T) {
	e := newTrunksEnv(t)
	const img, form = "/equipo/pv/gasto.svg", "/equipo/pv/gasto/imagen"
	on, off := url.Values{"dias": {"30"}}, url.Values{"dias": {"0"}}
	if w := e.get(t, img); w.Code != http.StatusNotFound {
		t.Fatalf("apagada por omisión: %d", w.Code)
	}
	e.cpost(t, form, on) // sin sesión
	if w := e.get(t, img); w.Code != http.StatusNotFound {
		t.Fatalf("sin sesión no se enciende: %d", w.Code)
	}
	e.login(t)
	ctx := context.Background()
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "de-otro", Name: "De otro", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: otra.ID, Slug: "ajeno", Name: "Ajeno", JigdProject: "ajeno", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if w := e.cpost(t, "/de-otro/ajeno/gasto/imagen", on); w.Code != http.StatusNotFound {
		t.Fatalf("proyecto de otro dueño: %d", w.Code)
	}
	if w := e.cpost(t, form, on); w.Code != http.StatusSeeOther {
		t.Fatalf("encender: %d", w.Code)
	}
	if w := e.get(t, img); w.Code != http.StatusOK || !strings.Contains(body(w), "tokens (30 días): 0") {
		t.Fatalf("encendida: %d %s", w.Code, body(w))
	}
	if _, err := e.pl.Exec(ctx, `UPDATE org_members SET role = 'maintainer' WHERE user_id = (SELECT id FROM users WHERE handle = 'ana')`); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, form, off)
	if w := e.get(t, img); w.Code != http.StatusOK {
		t.Fatalf("sin ser dueña no se apaga: %d", w.Code)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE org_members SET role = 'owner' WHERE user_id = (SELECT id FROM users WHERE handle = 'ana')`); err != nil {
		t.Fatal(err)
	}
	if w := e.cpost(t, form, off); w.Code != http.StatusSeeOther {
		t.Fatalf("apagar: %d", w.Code)
	}
	if w := e.get(t, img); w.Code != http.StatusNotFound {
		t.Fatalf("apagada: %d", w.Code)
	}
}

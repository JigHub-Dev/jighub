package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Los topes de toda la instalación (internal/politica): se endurecen por la API, rigen aunque se escriba la base a mano y el
// modo privado cierra lo que se veía sin cuenta.
func TestTopesDeLaInstalacion(t *testing.T) {
	e := newEnv(t)
	adminDeLaInstalacion(t, e)
	ctx := context.Background()
	page := e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "org.read", "user.read", "instance.manage"}, "alcance": {"todos"}})
	tok := tokenRe.FindString(body(page))
	if tok == "" {
		t.Fatal("sin token")
	}
	put := func(in string) (int, map[string]any) {
		r := httptest.NewRequest(http.MethodPut, origin+"/api/v1/instance/caps", strings.NewReader(in))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	visibility := func() (v string) {
		if err := e.pl.QueryRow(ctx, `SELECT visibility FROM projects WHERE slug = 'jig'`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	open := func() {
		if _, err := e.pl.Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`); err != nil {
			t.Fatal(err)
		}
	}
	open()
	if w := e.anon(t, "/equipo/jig/"); w.Code != 200 {
		t.Fatalf("público sin topes: %d", w.Code)
	}

	// Modo privado: sin sesión ni token no se ve; con ellos, sí.
	if code, out := put(`{"private_mode":true}`); code != 200 || out["private_mode"] != true {
		t.Fatalf("modo privado: %d %v", code, out)
	}
	for _, path := range []string{"/equipo/jig/", "/", "/buscar", "/u/ana", "/api/v1/projects/equipo/jig"} {
		if w := e.anon(t, path); w.Code == 200 {
			t.Errorf("%s se ve sin cuenta en modo privado", path)
		}
	}
	if w := e.anon(t, "/entrar"); w.Code != 200 {
		t.Errorf("no se puede ni entrar: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/"); w.Code != 200 {
		t.Errorf("con sesión: %d", w.Code)
	}
	if code, _ := e.api(t, "/api/v1/projects/equipo/jig", tok); code != 200 {
		t.Errorf("con token: %d", code)
	}
	if code, _ := put(`{"private_mode":false}`); code != 403 {
		t.Errorf("la API aflojó el modo privado: %d", code)
	}

	// Visibilidad máxima: cerrar lo que existe se confirma, y después nada vuelve a pasar del tope.
	if code, _ := put(`{"max_visibility":"internal"}`); code != 409 {
		t.Fatalf("sin confirmar: %d", code)
	}
	if visibility() != "public" {
		t.Fatal("cambió sin confirmar")
	}
	if code, out := put(`{"max_visibility":"internal","confirm":true}`); code != 200 {
		t.Fatalf("tope de visibilidad: %d %v", code, out)
	}
	open()
	if v := visibility(); v != "internal" {
		t.Errorf("la base dejó pasar del tope: %s", v)
	}
	if code, _ := put(`{"max_visibility":"public"}`); code != 403 {
		t.Errorf("la API aflojó la visibilidad: %d", code)
	}
	// Sin nada público, las páginas de persona y de organización tampoco se ven sin cuenta.
	for _, path := range []string{"/equipo", "/u/ana", "/u/ana.atom", "/orgs/equipo/versiones.atom"} {
		if w := e.anon(t, path); w.Code == 200 {
			t.Errorf("%s se ve sin cuenta con tope de visibilidad", path)
		}
	}
	if w := e.get(t, "/u/ana"); w.Code != 200 {
		t.Errorf("la persona con sesión: %d", w.Code)
	}

	// Días de token: rige al crear y no se afloja por aquí.
	if code, out := put(`{"max_token_days":7}`); code != 200 {
		t.Fatalf("tope de días: %d %v", code, out)
	}
	long := e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"largo"}, "dias": {"30"}, "permiso": {"project.read"}, "alcance": {"todos"}})
	if tokenRe.MatchString(body(long)) {
		t.Error("se creó un token más largo que el tope de la instalación")
	}
	if code, _ := put(`{"max_token_days":30}`); code != 403 {
		t.Errorf("la API aflojó los días: %d", code)
	}
}

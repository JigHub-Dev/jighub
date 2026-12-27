package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/config"
)

// pide hace un GET anunciando los idiomas del navegador.
func (e *env) pide(t *testing.T, path, accept string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
	r.Header.Set("Accept-Language", accept)
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func tieneTodo(t *testing.T, donde string, w *httptest.ResponseRecorder, textos ...string) {
	t.Helper()
	for _, s := range textos {
		if !strings.Contains(body(w), s) {
			t.Errorf("%s (%d): falta %q", donde, w.Code, s)
		}
	}
}

func TestLaBarraEnElIdiomaDeCadaUno(t *testing.T) {
	e := newEnv(t)
	e.login(t)

	en := e.pide(t, "/proyectos", "en-GB,en;q=0.9")
	tieneTodo(t, "inglés", en, `<html lang="en"`, "Skip to content", "Notifications", "Keyboard shortcuts", `aria-label="Your space"`, `name="idioma" value="es"`)
	es := e.pide(t, "/proyectos", "es-CO,es;q=0.9,en;q=0.8")
	tieneTodo(t, "español", es, `<html lang="es"`, "Saltar al contenido", "Avisos", "Atajos de teclado", `aria-label="Tu espacio"`)
	if v := strings.Join(en.Header().Values("Vary"), ", "); !strings.Contains(v, "Accept-Language") || !strings.Contains(v, "Cookie") {
		t.Errorf("Vary %q: una caché podría dar la página en el idioma de otra persona", v)
	}

	// El selector guarda en la cuenta, que desde entonces manda sobre el navegador.
	w := e.post(t, "/idioma", url.Values{"idioma": {"es"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("elegir idioma: %d %q", w.Code, w.Header().Get("Location"))
	}
	var elegido string
	if err := e.pl.QueryRow(context.Background(), `SELECT language FROM users WHERE handle = 'ana'`).Scan(&elegido); err != nil || elegido != "es" {
		t.Fatalf("idioma de la cuenta: %q %v", elegido, err)
	}
	tieneTodo(t, "cuenta en español, navegador en inglés", e.pide(t, "/proyectos", "en-US"), `<html lang="es"`, "Avisos")

	if w := e.post(t, "/idioma", url.Values{"idioma": {"fr"}}, nil); w.Code != http.StatusBadRequest {
		t.Errorf("un idioma que no hay: %d", w.Code)
	}
}

func TestLaPortadaEnLosDosIdiomas(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Mode = config.ModeCloud })
	e.login(t)
	anon := &env{h: e.h}

	tieneTodo(t, "portada en inglés", anon.pide(t, "/", "en"), `<html lang="en"`, "Many write code at once", "How it works", "Every change has its number.")
	tieneTodo(t, "portada en español", anon.pide(t, "/", "es"), `<html lang="es"`, "Muchos programan a la vez", "Cómo funciona", "Cada cambio tiene su número.")

	// Sin cuenta, el selector guarda en el navegador.
	w := anon.post(t, "/idioma", url.Values{"idioma": {"es"}}, nil)
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "jighub_idioma" {
			cookie = c
		}
	}
	if w.Code != http.StatusSeeOther || cookie == nil || cookie.Value != "es" {
		t.Fatalf("elegir sin cuenta: %d %v", w.Code, cookie)
	}
	tieneTodo(t, "cookie sobre el navegador", anon.pide(t, "/", "en", cookie), "Muchos programan a la vez")
}

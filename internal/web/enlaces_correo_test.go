package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/store"
)

// useLink pulsa el botón de la pantalla a la que lleva un enlace de recuperación.
func (e *env) useLink(t *testing.T, link string) *httptest.ResponseRecorder {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	base := u.Scheme + "://" + u.Host
	return e.linkPost(u, map[string]string{"Origin": base})
}

func (e *env) linkPost(link *url.URL, hdr map[string]string) *httptest.ResponseRecorder {
	form := url.Values{"t": {link.Query().Get("t")}}
	r := httptest.NewRequest(http.MethodPost, link.Scheme+"://"+link.Host+link.Path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// Un antivirus de correo abre el enlace antes que la persona: ni GET ni HEAD lo gastan. Lo gasta el botón, una vez.
func TestOpeningTheRecoveryLinkDoesNotSpendIt(t *testing.T) {
	e := newEnv(t)
	if _, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "ana", DisplayName: "Ana"}); err != nil {
		t.Fatal(err)
	}
	link, err := e.service.RecoveryLinkFor(context.Background(), "http://localhost:8080", "ana")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}

	private := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if p, c := w.Header().Get("Referrer-Policy"), w.Header().Get("Cache-Control"); p != "strict-origin" || c != "no-store" {
			t.Fatalf("cabeceras del enlace: Referrer-Policy %q, Cache-Control %q", p, c)
		}
		if cookieOf(w, auth.CookieName) != nil {
			t.Fatal("abrir el enlace no abre sesión")
		}
	}
	nonce := regexp.MustCompile(`nonce="[^"]*"`)
	open := func(path, token string) string {
		t.Helper()
		w := e.get(t, path)
		private(w)
		page := expect(t, w, http.StatusOK, "Recuperar mi cuenta", "se cerrarán tus otras sesiones", `method="post"`, `action="/recuperar"`)
		return nonce.ReplaceAllString(strings.ReplaceAll(page, token, "TOKEN"), "")
	}
	var good string
	for range 3 {
		good = open(u.RequestURI(), u.Query().Get("t"))
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, httptest.NewRequest(http.MethodHead, link, nil))
	private(w)
	if open("/recuperar?t=inventado-por-nadie", "inventado-por-nadie") != good {
		t.Fatal("la pantalla no puede decir si el enlace sirve")
	}

	// Otro sitio no puede pulsar el botón: ni lo gasta.
	if w := e.linkPost(u, map[string]string{"Origin": "null", "Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusForbidden {
		t.Fatalf("POST de otro sitio: %d", w.Code)
	}
	if w := e.linkPost(u, map[string]string{"Origin": "null"}); w.Code != http.StatusForbidden {
		t.Fatalf("POST con «Origin: null»: %d", w.Code)
	}
	// Un navegador sin Sec-Fetch-* (Safari anterior a 16.4) manda solo el origen.
	browser := map[string]string{"Origin": "http://localhost:8080"}
	first := e.linkPost(u, browser)
	if first.Code != http.StatusSeeOther || first.Header().Get("Location") != "/proyectos" {
		t.Fatalf("el botón abre sesión y saca el token de la dirección: %d %q", first.Code, first.Header().Get("Location"))
	}
	if cookieOf(first, auth.CookieName) == nil {
		t.Fatal("falta la sesión")
	}
	second := e.linkPost(u, browser)
	expect(t, second, http.StatusUnauthorized, "Ese enlace ya no sirve")
	if cookieOf(second, auth.CookieName) != nil {
		t.Fatal("el segundo POST no abre sesión")
	}
}

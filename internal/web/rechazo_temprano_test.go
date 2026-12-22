package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/auth"
)

// Un rechazo temprano no lee la sesión: no puede decir «Entrar» a quien quizá ya entró.
func TestEarlyRefusalOffersNoLogin(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/acme/web/subir", nil)
	r.Header.Set("Accept", "text/html")
	r.Header.Set("Referer", "http://example.com/acme/web/subir?paso=2")
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "sesion"})
	w := httptest.NewRecorder()
	refuseEarly(w, r, http.StatusRequestEntityTooLarge, "Es demasiado grande", "Acórtalo.", "grande")
	body := w.Body.String()
	if w.Code != http.StatusRequestEntityTooLarge || strings.Contains(body, "Entrar") {
		t.Fatalf("estado %d o la página ofrece «Entrar»: %s", w.Code, body)
	}
	for _, want := range []string{`href="/acme/web/subir?paso=2"`, "data-volver", ">Volver<", ">Inicio<"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q", want)
		}
	}
}

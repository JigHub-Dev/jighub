package web_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/web/vistas/vbase"
)

// Con la sesión vencida, un enlace seguido con hx-boost recuerda adónde iba; lo que una página pide por su cuenta y los
// envíos, no.
func TestSesionVencidaRecuerdaElEnlaceSeguido(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, c := range []struct {
		name, method string
		headers      map[string]string
		want         string
	}{
		{"navegación", http.MethodGet, map[string]string{"Accept": "text/html"}, "/ajustes/perfil?x=1"},
		{"enlace con hx-boost", http.MethodGet, map[string]string{"Accept": "*/*", "HX-Request": "true", "HX-Boosted": "true"}, "/ajustes/perfil?x=1"},
		{"refresco de la página", http.MethodGet, map[string]string{"Accept": "*/*", "HX-Request": "true"}, ""},
		{"petición sin página", http.MethodGet, map[string]string{"Accept": "application/json"}, ""},
		{"envío", http.MethodPost, map[string]string{"Accept": "text/html", "Origin": origin}, ""},
	} {
		r := httptest.NewRequest(c.method, origin+"/ajustes/perfil?x=1", nil)
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "vencida"})
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" {
			t.Errorf("%s: %d %q, quiero ir a /entrar", c.name, w.Code, w.Header().Get("Location"))
		}
		got := ""
		for _, k := range w.Result().Cookies() {
			if k.Name == vbase.ReturnCookie {
				b, _ := base64.RawURLEncoding.DecodeString(k.Value)
				got = string(b)
			}
		}
		if got != c.want {
			t.Errorf("%s: recuerda %q, quiero %q", c.name, got, c.want)
		}
	}
}

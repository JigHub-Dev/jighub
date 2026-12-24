package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/tope"
)

// puertaDePrueba es la puerta con tres peticiones por minuto y detrás un verificador: la cookie «cuenta.n» es de «cuenta»
// mientras no esté en revocadas; «mala» no vale.
func puertaDePrueba(revocadas map[string]bool) func(cookie string) *httptest.ResponseRecorder {
	s := testServer(config.Config{})
	h := s.guardWith(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(auth.CookieName)
		if err != nil {
			return
		}
		cuenta, _, _ := strings.Cut(c.Value, ".")
		if revocadas[c.Value] || cuenta == "mala" {
			tope.Refused(r.Context(), tope.ByCookie)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		tope.Proven(r.Context(), tope.ByCookie, cuenta)
	}), newWindowLimiter(3, time.Minute))
	return func(cookie string) *httptest.ResponseRecorder {
		r := req("GET", "/proyectos", "203.0.113.9:1", nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
}

func quiere(t *testing.T, w *httptest.ResponseRecorder, code int, que string) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("%s: %d, se esperaba %d (%s)", que, w.Code, code, w.Body)
	}
}

func TestQuienSeIdentificaNoComparteElCupoDeSuDireccion(t *testing.T) {
	do := puertaDePrueba(map[string]bool{})
	// Un equipo tras una sola IP: cada cuenta tiene su cupo.
	for _, cuenta := range []string{"ana", "beto", "carla", "dani"} {
		for i := range 3 {
			quiere(t, do(cuenta+".1"), 200, cuenta+" "+string(rune('1'+i)))
		}
	}
	// La cuenta manda, aunque tenga varias sesiones.
	quiere(t, do("ana.2"), 200, "la primera de otra sesión entra por la dirección y ya está gastada la cuenta")
	w := do("ana.1")
	quiere(t, w, 429, "ana pasó su cupo")
	if !strings.Contains(w.Body.String(), "de tu cuenta") || w.Header().Get("Retry-After") == "" {
		t.Errorf("el 429 dice qué límite fue y cuándo: %q %v", w.Body, w.Header())
	}
}

func TestLoAnonimoYLoQueNoValeSigueContandoPorDireccion(t *testing.T) {
	do := puertaDePrueba(map[string]bool{})
	quiere(t, do("ana.1"), 200, "con sesión")
	for i := range 3 {
		code := 200
		cookie := ""
		if i > 0 {
			code, cookie = 401, "mala."+string(rune('0'+i))
		}
		quiere(t, do(cookie), code, "anónimo o sin valer")
	}
	w := do("")
	quiere(t, w, 429, "la dirección está llena")
	if !strings.Contains(w.Body.String(), "desde tu dirección") {
		t.Errorf("%q", w.Body)
	}
	quiere(t, do("mala.9"), 429, "una credencial inventada no se libra")
	// La sesión ya verificada no paga por lo que llegue de su dirección.
	quiere(t, do("ana.1"), 200, "ana con la dirección llena")
}

func TestUnaCredencialRevocadaVuelveAContarPorDireccion(t *testing.T) {
	revocadas := map[string]bool{}
	do := puertaDePrueba(revocadas)
	quiere(t, do("ana.1"), 200, "antes de revocarla")
	revocadas["ana.1"] = true
	for range 3 { // el primer fallo ya cuenta contra la dirección
		quiere(t, do("ana.1"), 401, "revocada")
	}
	quiere(t, do("ana.1"), 429, "repetirla no salta el límite")
}

func TestElTopeDeLaPuertaALaAPIVaComoError(t *testing.T) {
	s := testServer(config.Config{})
	h := s.guardWith(http.HandlerFunc(ok200), newWindowLimiter(1, time.Minute))
	var w *httptest.ResponseRecorder
	for range 2 {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req("GET", "/api/v1/projects", "203.0.113.9:1", nil))
	}
	quiere(t, w, 429, "segunda petición")
	for _, want := range []string{`"code":"rate_limited"`, `"scope":"address"`, `"limit_per_minute":1`, `"retry_after_seconds"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("falta %s en %s", want, w.Body)
		}
	}
}

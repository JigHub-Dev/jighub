package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/auth"
)

// empezar pulsa el botón de jighub que lleva al proveedor (un POST). La entrada de prueba y lo que no es /sso/ («confirma que
// eres tú») son enlaces.
func (e *ssoEnv) empezar(t *testing.T, start string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	if !strings.HasPrefix(start, "/sso/") || strings.Contains(start, "prueba=1") {
		return e.do(t, http.MethodGet, start, nil, cookies...)
	}
	return e.do(t, http.MethodPost, strings.Replace(start, "/saml/entrar", "/entrar", 1), url.Values{}, cookies...)
}

// aceptar pulsa «Entrar como…» si la respuesta se quedó preguntando; si no, la devuelve tal cual.
func (e *ssoEnv) aceptar(t *testing.T, w *httptest.ResponseRecorder, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	pending := cookieOf(w, "jighub_cambio_sso")
	if pending == nil {
		return w
	}
	return e.do(t, http.MethodPost, "/sso/cambiar", url.Values{"accion": {"entrar"}, "org": {"equipo"}}, append(cookies, pending)...)
}

// Un enlace (GET) a la entrada manda al proveedor, que puede contestar solo y con la cuenta que quiera: sin sesión, nada se
// abre hasta que la persona lo confirma en jighub.
func TestSSOPorEnlaceNoAbreSesionSinPreguntar(t *testing.T) {
	for nombre, armar := range map[string]func(t *testing.T) (*ssoEnv, func() *httptest.ResponseRecorder){
		"oidc": func(t *testing.T) (*ssoEnv, func() *httptest.ResponseRecorder) {
			e := newSSOEnv(t)
			e.arm(t)
			e.idp.Subject, e.idp.Claims["email"] = "sub-ajena", "ajena@empresa.test"
			return e, func() *httptest.ResponseRecorder {
				t.Helper()
				loc, cer := hacia(t, e.do(t, http.MethodGet, "/sso/"+ssoRef+"/entrar", nil))
				back, err := url.Parse(e.idp.Authorize(t, loc))
				if err != nil {
					t.Fatal(err)
				}
				return e.do(t, http.MethodGet, back.RequestURI(), nil, cer)
			}
		},
		"saml": func(t *testing.T) (*ssoEnv, func() *httptest.ResponseRecorder) {
			e := newSAMLEnv(t)
			e.arm(t)
			return e.ssoEnv, func() *httptest.ResponseRecorder {
				t.Helper()
				loc, cer := hacia(t, e.do(t, http.MethodGet, "/sso/"+ssoRef+"/saml/entrar", nil))
				return e.contestar(t, loc, "ajena@empresa.test", cer)
			}
		},
	} {
		t.Run(nombre, func(t *testing.T) {
			e, porEnlace := armar(t)

			w := porEnlace()
			expect(t, w, http.StatusOK, "Confirma la entrada", `action="/sso/cambiar"`, "Entrar como", "Cancelar")
			pending := cookieOf(w, "jighub_cambio_sso")
			if cookieOf(w, auth.CookieName) != nil || pending == nil || !pending.HttpOnly {
				t.Fatal("la sesión espera aparte, en una cookie HttpOnly")
			}
			_, token, _ := strings.Cut(pending.Value, ".")

			// Con otra sesión abierta desde entonces, ya no se puede contestar, y la sesión en espera se cierra.
			x := e.do(t, http.MethodPost, "/sso/cambiar", url.Values{"accion": {"entrar"}, "org": {"equipo"}}, e.cookie, pending)
			if x.Code != http.StatusSeeOther || cookieOf(x, auth.CookieName) != nil {
				t.Fatalf("contestada con otra cuenta: %d", x.Code)
			}
			if e.viva(t, token) {
				t.Error("la sesión en espera sigue valiendo")
			}

			// Cancelar la cierra.
			w = porEnlace()
			pending = cookieOf(w, "jighub_cambio_sso")
			if pending == nil {
				t.Fatalf("segunda entrada: %d", w.Code)
			}
			_, token, _ = strings.Cut(pending.Value, ".")
			no := e.do(t, http.MethodPost, "/sso/cambiar", url.Values{"accion": {"seguir"}, "org": {"equipo"}}, pending)
			if no.Code != http.StatusSeeOther || cookieOf(no, auth.CookieName) != nil {
				t.Fatalf("cancelar: %d", no.Code)
			}
			if e.viva(t, token) {
				t.Error("la sesión cancelada sigue valiendo")
			}

			// Aceptar la abre.
			ok := e.aceptar(t, porEnlace())
			if c := cookieOf(ok, auth.CookieName); ok.Code != http.StatusSeeOther || c == nil {
				t.Fatalf("aceptar: %d", ok.Code)
			} else if !e.viva(t, c.Value) {
				t.Error("la sesión aceptada no vale")
			}
		})
	}
}

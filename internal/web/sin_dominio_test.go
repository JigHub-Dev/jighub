package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/store"
)

func TestConUnaIPLaWebDiceComoEntrar(t *testing.T) {
	const ip = "https://192.168.1.10"
	e := newEnv(t, func(c *config.Config) {
		c.BaseURL, c.GitHub = ip, config.OAuthApp{ClientID: "id", ClientSecret: "secreto"} // sin proveedor no arrancaría
	})
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, ip+path, strings.NewReader(body))
		if method == http.MethodPost {
			r.Header.Set("Origin", ip)
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	if page := expect(t, do(http.MethodGet, "/registro", ""), 200, "jighub admin crear-dueno"); strings.Contains(page, `data-passkey="registro"`) {
		t.Error("se ofrece crear una passkey que el navegador no puede crear")
	}
	expect(t, do(http.MethodPost, "/registro/inicio", `{"handle":"ana"}`), http.StatusConflict, "dirección IP")

	if _, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "ana", DisplayName: "Ana"}); err != nil {
		t.Fatal(err)
	}
	if page := expect(t, do(http.MethodGet, "/entrar", ""), 200, "dirección IP", "GitHub"); strings.Contains(page, "Entrar con passkey") {
		t.Error("se ofrece entrar con passkey")
	}
	expect(t, do(http.MethodPost, "/entrar/inicio", "{}"), http.StatusConflict, "enlace de entrada")
	expect(t, do(http.MethodGet, "/recuperar", ""), 200, "dirección IP")
}

package web_test

// Los permisos de exportar e importar issues por la API: el token que los lleva se crea confirmando la identidad, solo para
// uno mismo, y el servidor entero (no solo la API) deja pasar el archivo.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestTokenDeArchivoDeIssues(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco") // registra el proyecto
	e.activarTOTP(t)
	recien := e.cookie
	form := url.Values{"nombre": {"Mudanza"}, "dias": {"30"}, "permiso": {"issues.export", "issues.import"}, "alcance": {"todos"}}

	e.cookie = e.sesionSinConfirmar(t, "ana")
	expect(t, e.cpost(t, "/ajustes/tokens", form), 200, pideConfirmar)
	if n := e.cuenta(t, `SELECT count(*) FROM api_tokens`); n != 0 {
		t.Fatalf("sin confirmar se creó el token: %d", n)
	}

	e.cookie = recien
	expect(t, e.get(t, "/ajustes/tokens"), 200, `value="issues.export"`, `value="issues.import"`)
	tok := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", form), 200, "Token «Mudanza»"))

	// El de un agente no los ofrece ni los admite.
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	if page := body(e.get(t, "/ajustes/agentes/robot/tokens")); strings.Contains(page, `value="issues.export"`) || strings.Contains(page, `value="issues.import"`) {
		t.Error("la página de tokens de un agente ofrece los permisos personales")
	}
	e.cpost(t, "/ajustes/agentes/robot/tokens", form)
	if n := e.cuenta(t, `SELECT count(*) FROM api_tokens`); n != 1 {
		t.Fatalf("se emitió a un agente: %d tokens", n)
	}

	// Sin sesión, con el token, contra el servidor entero.
	api := func(method, token string, length int64, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+"/api/v1/projects/equipo/jig/"+path, strings.NewReader(""))
		if length > 0 {
			req.ContentLength = length
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, req)
		return w
	}
	for _, path := range []string{"issue-exports", "issue-imports"} { // las rutas están conectadas a los servicios de la web
		if w := api("GET", tok, 0, path); w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	// La subida admite lo mismo que la de la web, y solo esa ruta: las demás de la API siguen en su tope.
	if w := api("POST", "", 100<<20, "issue-imports"); w.Code != http.StatusUnauthorized {
		t.Errorf("un archivo de 100 MiB en la ruta de subir: %d", w.Code)
	}
	if w := api("POST", "", 300<<20, "issue-imports"); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("uno de 300 MiB: %d", w.Code)
	}
	if w := api("POST", "", 100<<20, "issues"); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("100 MiB en otra ruta: %d", w.Code)
	}
}

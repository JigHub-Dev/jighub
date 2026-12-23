package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPrimerosPasosDeLaCuentaEnLaTerminal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/user/first-steps" {
			t.Errorf("pidió %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"done":1,"total":2,"steps":[{"title":"Registra una passkey","done":true,"url":"https://x/bienvenida"},{"title":"Crea un token","done":false,"url":"https://x/ajustes/tokens"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "primeros-pasos")
	if code != 0 || !strings.Contains(out, "1 de 2 hechos.") || !strings.Contains(out, "[x] Registra una passkey") || !strings.Contains(out, "[ ] Crea un token  https://x/ajustes/tokens") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}

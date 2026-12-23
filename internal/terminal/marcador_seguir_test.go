package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrdenMarcadorSeguirConservaLoVigilado(t *testing.T) {
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/acme/abierto/release-watch" {
			t.Errorf("pidió %s", r.URL.Path)
		}
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			sent = string(b)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"releases":true,"markers":[{"name":"produccion","tx":3,"watching":true},{"name":"otro","tx":1,"watching":false}]}`)
	}))
	defer srv.Close()

	code, out, errs := correr(conSesion(t, srv.URL), "marcador", "seguir", "acme/abierto", "entorno-*")
	if code != salidaBien || !strings.Contains(out, "Sigues entorno-*") {
		t.Fatalf("seguir: %d %q %s", code, out, errs)
	}
	if !strings.Contains(sent, `"markers":["produccion","entorno-*"]`) || !strings.Contains(sent, `"releases":true`) {
		t.Errorf("envió %s", sent)
	}
	code, out, errs = correr(conSesion(t, srv.URL), "marcador", "dejar", "acme/abierto", "@produccion")
	if code != salidaBien || !strings.Contains(sent, `"markers":[]`) {
		t.Errorf("dejar: %d %q %s %s", code, out, errs, sent)
	}
}

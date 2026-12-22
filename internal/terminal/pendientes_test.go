package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMarcarAvisosYVerPendientes(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI()+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			_, _ = io.WriteString(w, `{"state":"hecha"}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"org":"o","project":"p","number":3,"title":"Una guía","author":"beto"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	if code, _, errs := correr(dir, "aviso", "hecho", "12"); code != 0 {
		t.Fatalf("aviso hecho: %d %s", code, errs)
	}
	code, out, errs := correr(dir, "pendientes")
	if code != 0 || !strings.Contains(out, "o/p #3") {
		t.Fatalf("pendientes: %d %s %s", code, out, errs)
	}
	junto := strings.Join(pedido, "\n")
	for _, quiero := range []string{"PUT /api/v1/user/notifications/12 ", `"state":"hecha"`, "GET /api/v1/proposals?ver=pedidas"} {
		if !strings.Contains(junto, quiero) {
			t.Errorf("falta %q en:\n%s", quiero, junto)
		}
	}
}

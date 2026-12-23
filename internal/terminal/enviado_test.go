package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnviado(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"yours":1,"theirs":0,"done":0,"items":[{"org":"acme","project":"web","kind":"proposal","number":3,"title":"Arregla","by":"bot","turn":"yours","summary":"@ana pidió cambios.","updated_at":"2026-12-22T00:00:00Z"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "enviado", "--turno", "mio")
	if code != 0 || !strings.Contains(out, "acme/web#3") || !strings.Contains(out, "@ana pidió cambios.") {
		t.Fatalf("enviado: %d %s %s", code, out, errs)
	}
	if code, _, _ := correr(dir, "enviado", "--turno", "nadie"); code != salidaUso {
		t.Errorf("un turno que no existe: %d", code)
	}
	if len(pedido) != 1 || pedido[0] != "GET /api/v1/user/contributions?turn=yours" {
		t.Errorf("pidió: %v", pedido)
	}
}

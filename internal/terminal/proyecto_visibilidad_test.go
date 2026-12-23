package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProyectoVisibilidadPideElCambio(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = r.Method + " " + r.URL.Path + " " + string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"org":"acme","slug":"tienda","visibility":"public"}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "proyecto", "visibilidad", "acme/tienda", "public")
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	if want := `PUT /api/v1/projects/acme/tienda/visibility {"visibility":"public"}`; pedido != want {
		t.Errorf("pidió %s", pedido)
	}
	if !strings.Contains(out, "acme/tienda queda public") {
		t.Errorf("salida: %s", out)
	}
}

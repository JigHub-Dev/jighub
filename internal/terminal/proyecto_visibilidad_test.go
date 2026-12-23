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

// Con claves en la historia jh enseña dónde están y qué marca poner; con la marca manda las rutas confirmadas.
func TestProyectoVisibilidadConClaves(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = string(b)
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(pedido, "allow_secrets") {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"error":{"code":"possible_secret","message":"Están en: conf.go, línea 3 (@2): Clave de acceso de AWS.","details":{"set":{"allow_secrets":["conf.go","v1.go"]}}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"org":"acme","slug":"tienda","visibility":"public"}`)
	}))
	defer srv.Close()
	code, _, errs := correr(conSesion(t, srv.URL), "proyecto", "visibilidad", "acme/tienda", "public")
	if code == 0 || !strings.Contains(errs, "conf.go, línea 3 (@2)") || !strings.Contains(errs, "--permitir-secretos conf.go,v1.go") {
		t.Fatalf("%d %s", code, errs)
	}
	if code, _, errs = correr(conSesion(t, srv.URL), "proyecto", "visibilidad", "acme/tienda", "public", "--permitir-secretos", "conf.go,v1.go"); code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	if !strings.Contains(pedido, `"allow_secrets":["conf.go","v1.go"]`) {
		t.Errorf("pidió %s", pedido)
	}
}

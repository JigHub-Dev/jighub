package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProyectoCrearEnsenaLaOrdenDeSubida(t *testing.T) {
	const orden = "jig --server https://jig.example.com git upload . --project Tienda"
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = r.Method + " " + r.URL.Path + " " + string(b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"project":{"org":"acme","slug":"Tienda","visibility":"private"},"upload_command":"`+orden+`","upload_note":"Dentro de tu carpeta."}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "proyecto", "crear", "acme/Tienda", "--titulo", "La tienda")
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	// El nombre va como se escribió: lo valida el servidor.
	if want := `POST /api/v1/orgs/acme/projects/empty {"description":"","name":"La tienda","slug":"Tienda","visibility":""}`; pedido != want {
		t.Errorf("pidió %s", pedido)
	}
	if !strings.Contains(out, "\n  "+orden+"\n") {
		t.Errorf("sin la orden exacta: %s", out)
	}
}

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
	if !strings.Contains(out, "jh subir . --dueno acme --nombre Tienda") {
		t.Errorf("sin la forma con jh: %s", out)
	}
}

func TestProyectoDesdePlantilla(t *testing.T) {
	var pedidos []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedidos = append(pedidos, r.Method+" "+r.URL.Path+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[{"template":"acme/base-go","name":"Base en Go"}],"next_cursor":null}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"project":{"org":"acme","slug":"tienda","visibility":"private"},"skipped_files":[".env"],"not_copied":[]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	if code, out, errs := correr(dir, "proyecto", "plantillas", "acme"); code != 0 || !strings.Contains(out, "acme/base-go") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	code, out, errs := correr(dir, "proyecto", "crear", "acme/tienda", "--plantilla", "acme/base-go")
	if code != 0 || !strings.Contains(out, "desde acme/base-go") || !strings.Contains(out, "sin copiar: .env") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if !strings.HasPrefix(pedidos[1], "POST /api/v1/orgs/acme/projects/from-template ") || !strings.Contains(pedidos[1], `"template":"acme/base-go"`) {
		t.Fatalf("pidió %v", pedidos)
	}
}

func TestProyectoCrearConLenguaje(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = string(b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"project":{"org":"acme","slug":"api","visibility":"private"},"upload_note":"Nació con sus primeros archivos."}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "proyecto", "crear", "acme/api", "--lenguaje", "go", "--licencia", "mit")
	if code != 0 || !strings.Contains(out, "Nació con") || strings.Contains(out, "jh subir") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if !strings.Contains(pedido, `"language":"go"`) || !strings.Contains(pedido, `"license":"mit"`) {
		t.Fatalf("pidió %s", pedido)
	}
	if code, _, _ := correr(dir, "proyecto", "crear", "acme/api", "--plantilla", "acme/base", "--readme"); code != salidaUso {
		t.Fatalf("plantilla con archivos sueltos: %d", code)
	}
}

package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// «propuesta diff» imprime el parche sin sangrar; con --a lo guarda tal cual, con sus retornos de carro, y no pisa nada.
func TestPropuestaDiff(t *testing.T) {
	const parche = "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-uno\r\n+dos\r\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/o/p/proposals/3/diff" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"number":3,"version":2,"base_tx":7,"omitted":["logo.bin"],"diff":"diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-uno\r\n+dos\r\n"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "propuesta", "diff", "o/p", "#3")
	if code != salidaBien || out != strings.ReplaceAll(parche, "\r", "") {
		t.Fatalf("salida: %d %q %s", code, out, errs)
	}
	if !strings.Contains(errs, "logo.bin") || !strings.Contains(errs, "--a ARCHIVO") {
		t.Fatalf("avisos: %q", errs)
	}

	destino := filepath.Join(t.TempDir(), "3.diff")
	if code, out, errs := correr(dir, "propuesta", "diff", "o/p", "3", "--a", destino); code != salidaBien || !strings.Contains(out, "sobre @7") {
		t.Fatalf("guardar: %d %s %s", code, out, errs)
	}
	if got, err := os.ReadFile(destino); err != nil || string(got) != parche {
		t.Fatalf("guardado: %q %v", got, err)
	}
	if code, _, errs := correr(dir, "propuesta", "diff", "o/p", "3", "--a", destino); code != salidaOtro || !strings.Contains(errs, "ya existe") {
		t.Fatalf("no pisa: %d %s", code, errs)
	}
}

// Con --desde pide solo lo que cambió; «revision» es la última revisada.
func TestPropuestaDiffDesde(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"number":3,"version":2,"base_tx":7,"since":1,"mixed":["a.txt"],"diff":"diff --git a/a.txt b/a.txt\n"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	if code, out, errs := correr(dir, "propuesta", "diff", "o/p", "3", "--desde", "revision"); code != salidaBien || pedido != "since=review" || !strings.Contains(out, "a.txt") || !strings.Contains(errs, "tronco") {
		t.Fatal(code, pedido, out, errs)
	}
	if code, _, errs := correr(dir, "propuesta", "diff", "o/p", "3", "--desde", "ayer"); code == salidaBien || !strings.Contains(errs, "--desde") {
		t.Fatal(code, errs)
	}
}

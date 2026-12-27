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

// «propuesta archivo» imprime el archivo como queda, o su tramo; con --a lo guarda tal cual.
func TestPropuestaArchivo(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/o/p/proposals/3/file" {
			http.NotFound(w, r)
			return
		}
		pedido = r.URL.RawQuery
		if r.URL.Query().Get("format") == "raw" {
			_, _ = io.WriteString(w, "uno\r\ndos\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"number":3,"version":2,"base_tx":7,"path":"src/a.txt","op":"modify","size":8,"encoding":"utf-8","content":"uno\ndos\n"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "propuesta", "archivo", "o/p", "#3", "src/a.txt")
	if code != salidaBien || out != "uno\ndos\n" || pedido != "path=src%2Fa.txt" || !strings.Contains(errs, "versión 2") {
		t.Fatalf("entero: %d %q %q %s", code, out, pedido, errs)
	}
	if code, out, errs := correr(dir, "propuesta", "archivo", "o/p", "3", "src/a.txt", "--lineas", "2"); code != salidaBien || out != "dos\n" {
		t.Fatalf("tramo: %d %q %s", code, out, errs)
	}
	destino := filepath.Join(t.TempDir(), "a.txt")
	if code, _, errs := correr(dir, "propuesta", "archivo", "o/p", "3", "src/a.txt", "--a", destino); code != salidaBien {
		t.Fatalf("guardar: %d %s", code, errs)
	}
	if got, err := os.ReadFile(destino); err != nil || string(got) != "uno\r\ndos\n" {
		t.Fatalf("guardado: %q %v", got, err)
	}
}

// Con --mezclado se pide lo juntado con la punta y se dice la orden que lo sube; --mantener conserva lo que no se nombra.
func TestPropuestaArchivoMezcladoYSubirlo(t *testing.T) {
	var pedido, enviado string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			enviado = string(b)
			_, _ = io.WriteString(w, `{"number":3,"version":3}`)
			return
		}
		pedido = r.URL.RawQuery
		_, _ = io.WriteString(w, `{"number":3,"version":2,"base_tx":9,"path":"b.txt","op":"modify","encoding":"utf-8","content":"a\nb\n","marked":true,"moved_from":"a.txt"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	destino := filepath.Join(t.TempDir(), "mi copia.txt")

	code, out, errs := correr(dir, "propuesta", "archivo", "o/p", "3", "a.txt", "--mezclado", "--a", destino)
	orden := "propuesta version o/p 3 --de 2 --base @9 --poner 'b.txt=" + destino + "' --mantener"
	if code != salidaBien || pedido != "on_tip=true&path=a.txt" || !strings.Contains(errs, orden) || !strings.Contains(errs, "marcas") {
		t.Fatalf("mezclado: %d %q %q %s", code, out, pedido, errs)
	}
	if got, err := os.ReadFile(destino); err != nil || string(got) != "a\nb\n" {
		t.Fatalf("guardado: %q %v", got, err)
	}
	code, _, errs = correr(dir, "propuesta", "version", "o/p", "3", "--de", "2", "--base", "@9", "--poner", "b.txt="+destino, "--mantener")
	if code != salidaBien || !strings.Contains(enviado, `"keep_rest":true`) {
		t.Fatalf("subir: %d %s %s", code, enviado, errs)
	}
}

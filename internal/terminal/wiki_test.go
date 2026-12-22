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

func TestWikiDesdeLaTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI()+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"abc","slug":"guia","title":"Guía","body":"# Uno\n","rev":3,"by":"ana","url":"https://x/y"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	archivo := filepath.Join(t.TempDir(), "guia.md")

	if code, _, errs := correr(dir, "pagina", "ver", "o/p", "guia", "--a", archivo); code != 0 {
		t.Fatalf("ver: %d %s", code, errs)
	}
	if got, err := os.ReadFile(archivo); err != nil || string(got) != "# Uno\n" {
		t.Fatalf("guardado: %q %v", got, err)
	}
	// Lo que ya existe no se pisa.
	if err := os.WriteFile(archivo, []byte("mío"), 0o644); err != nil {
		t.Fatal(err)
	}
	correr(dir, "pagina", "ver", "o/p", "guia", "--a", archivo)
	if got, _ := os.ReadFile(archivo); string(got) != "mío" {
		t.Errorf("pisó el archivo: %q", got)
	}
	if code, _, errs := correr(dir, "pagina", "editar", "o/p", "guia", "--version", "3", "--texto", "nuevo"); code != 0 {
		t.Fatalf("editar: %d %s", code, errs)
	}
	ultimo := pedido[len(pedido)-1]
	for _, quiero := range []string{"PATCH /api/v1/projects/o/p/wiki/pages/guia", `"base_rev":3`, `"page_id":"abc"`, `"body":"nuevo"`} {
		if !strings.Contains(ultimo, quiero) {
			t.Errorf("falta %q en %s", quiero, ultimo)
		}
	}
}

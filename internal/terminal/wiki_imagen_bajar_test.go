package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBajarUnaImagenDeLaWikiDesdeLaTerminal(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "datos")
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const id = "00000000-0000-0000-0000-000000000001"
	destino := filepath.Join(t.TempDir(), "foto.png")
	code, _, errs := correr(dir, "pagina", "imagen", "bajar", "o/p", "-/imagen/"+id, "--a", destino)
	if code != 0 || pedido != "/api/v1/projects/o/p/wiki/images/"+id {
		t.Fatalf("%d %q %s", code, pedido, errs)
	}
	if got, err := os.ReadFile(destino); err != nil || string(got) != "datos" {
		t.Fatalf("%q %v", got, err)
	}
	if code, _, _ := correr(dir, "pagina", "imagen", "bajar", "o/p", id, "--a", destino); code == 0 {
		t.Error("no debió pisar el archivo")
	}
}

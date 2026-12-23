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

func TestImagenesDeLaWikiDesdeLaTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI()+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		const img = `{"name":"foto","by":"ana","markdown":"![foto](-/imagen/x)"}`
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[`+img+`]}`)
			return
		}
		_, _ = io.WriteString(w, img)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	archivo := filepath.Join(t.TempDir(), "foto.png")
	if err := os.WriteFile(archivo, []byte{0, 1}, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := correr(dir, "pagina", "imagen", "subir", "o/p", archivo)
	if code != 0 || !strings.Contains(out, "![foto](-/imagen/x)") {
		t.Fatalf("subir: %d %s %s", code, out, errs)
	}
	if ultimo := pedido[len(pedido)-1]; !strings.Contains(ultimo, "POST /api/v1/projects/o/p/wiki/images ") ||
		!strings.Contains(ultimo, `"name":"foto"`) || !strings.Contains(ultimo, `"content_base64":"AAE="`) {
		t.Errorf("pidió %s", ultimo)
	}
	if code, out, errs := correr(dir, "pagina", "imagenes", "o/p"); code != 0 || !strings.Contains(out, "![foto]") {
		t.Errorf("lista: %d %s %s", code, out, errs)
	}
}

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

func TestImagenYCasillaDeUnIssue(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		pedido = append(pedido, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo)))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "ajeno"):
			// Sin poder comentar, o de otro dueño.
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"No puedes."}}`)
		case strings.HasSuffix(r.URL.Path, "/issue-images"):
			_, _ = io.WriteString(w, `{"id":"x","markdown":"![captura](-/imagen/x)"}`)
		default:
			_, _ = io.WriteString(w, `{"number":9,"title":"Paso dos"}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	foto := filepath.Join(t.TempDir(), "foto.png")
	if err := os.WriteFile(foto, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errs := correr(dir, "issue", "imagen", "o/p", foto)
	if code != 0 || pedido[len(pedido)-1] != `POST /api/v1/projects/o/p/issue-images {"content_base64":"cG5n"}` || !strings.Contains(out, "![captura](-/imagen/x)") {
		t.Fatalf("imagen: %d %q %s %v", code, out, errs, pedido)
	}
	code, out, errs = correr(dir, "issue", "casilla", "o/p", "#3", "2", "--visto", "abc")
	if code != 0 || pedido[len(pedido)-1] != `POST /api/v1/projects/o/p/issues/3/tasks/2/sub-issue {"text_version":"abc"}` || !strings.Contains(out, "#9") {
		t.Fatalf("casilla: %d %q %s %v", code, out, errs, pedido)
	}
	antes := len(pedido)
	if code, _, _ := correr(dir, "issue", "casilla", "o/p", "3", "2"); code != salidaUso || len(pedido) != antes {
		t.Errorf("sin --visto: %d", code)
	}
	if code, _, _ := correr(dir, "issue", "imagen", "ajeno/p", foto); code != salidaPermiso {
		t.Errorf("sin permiso: %d", code)
	}
}

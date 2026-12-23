package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestVersionNotasSeGuardanTalCual(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"notes":"## Cambios\n\n- arregla el login\n"}`)
	}))
	defer srv.Close()
	destino := filepath.Join(t.TempDir(), "notas.md")
	if code, _, errs := correr(conSesion(t, srv.URL), "version", "notas", "o/p", "--a", destino); code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	got, err := os.ReadFile(destino)
	if err != nil || string(got) != "## Cambios\n\n- arregla el login\n" {
		t.Fatalf("%v %q", err, got)
	}
	if code, _, _ := correr(conSesion(t, srv.URL), "version", "notas", "o/p", "--a", destino); code == 0 {
		t.Error("no puede pisar un archivo que ya existe")
	}
}

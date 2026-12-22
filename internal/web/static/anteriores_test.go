package static

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConservarAnteriores(t *testing.T) {
	dir := t.TempDir()
	viejo := filepath.Join(dir, "diff-AAAAAAAA.js")
	caduco := filepath.Join(dir, "diff-BBBBBBBB.js")
	for _, f := range []string{viejo, caduco, filepath.Join(dir, "secreto.txt")} {
		if err := os.WriteFile(f, []byte("// de la versión anterior"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hace := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(caduco, hace, hace); err != nil {
		t.Fatal(err)
	}
	h, err := Conservar(dir)
	if err != nil {
		t.Fatal(err)
	}
	get := func(n string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/"+n, nil))
		return w
	}
	if w := get("diff-AAAAAAAA.js"); w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("el de la versión anterior: %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	for _, n := range []string{"diff-BBBBBBBB.js", "secreto.txt", "../anteriores.go"} {
		if w := get(n); w.Code != 404 {
			t.Errorf("%s: %d", n, w.Code)
		}
	}
	// Los de esta versión, chunks incluidos, quedan guardados para la siguiente.
	for _, n := range manifest {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s no se guardó: %v", n, err)
		}
		if w := get(n); w.Code != 200 {
			t.Errorf("%s: %d", n, w.Code)
		}
	}
	if chunks, _ := filepath.Glob(filepath.Join(dir, "chunk-*.js")); len(chunks) == 0 {
		t.Error("falta el trozo común de las islas")
	}
	if _, err := Conservar(dir); err != nil { // arrancar otra vez no falla
		t.Fatal(err)
	}
}

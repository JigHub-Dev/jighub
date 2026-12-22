package terminal

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionSubirMandaElArchivoYCompruebaLaSuma(t *testing.T) {
	var metodo, ruta, consulta, tipo string
	var llego []byte
	mentir := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		metodo, ruta, consulta, tipo = r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Content-Type")
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		llego, _ = io.ReadAll(r.Body)
		suma := sha256.Sum256(llego)
		if mentir {
			suma[0]++
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"name":"app linux","sha256":"`+hex.EncodeToString(suma[:])+`"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	archivo := filepath.Join(t.TempDir(), "app linux")
	if err := os.WriteFile(archivo, []byte("binario"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errs := correr(dir, "version", "subir", "o/p", "v1", archivo, "--reemplazar")
	if code != 0 || !strings.Contains(out, "app linux") {
		t.Fatalf("subir: %d %q %q", code, out, errs)
	}
	if metodo != http.MethodPost || ruta != "/api/v1/projects/o/p/releases/v1/assets/app%20linux" || consulta != "replace=true" ||
		tipo != "application/octet-stream" || string(llego) != "binario" {
		t.Fatalf("petición: %s %s ?%s %s %q", metodo, ruta, consulta, tipo, llego)
	}

	mentir = true
	if code, _, errs = correr(dir, "version", "subir", "o/p", "v1", archivo); code == 0 || !strings.Contains(errs, "no coincide") || consulta != "" {
		t.Fatalf("una suma distinta no es un éxito: %d %q ?%s", code, errs, consulta)
	}

	ruta = ""
	for _, malo := range []string{"../x", "a/b", ".."} {
		if code, _, _ = correr(dir, "version", "quitar-archivo", "o/p", "v1", malo); code != 2 || ruta != "" {
			t.Fatalf("%q no llega al servidor: %d %q", malo, code, ruta)
		}
	}
	if code, _, errs = correr(dir, "version", "quitar-archivo", "o/p", "v1", "app linux"); code != 0 || metodo != http.MethodDelete {
		t.Fatalf("quitar: %d %q %s", code, errs, metodo)
	}
}

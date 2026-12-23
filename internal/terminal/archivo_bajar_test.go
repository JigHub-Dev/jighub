package terminal

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tarDePrueba(t *testing.T, entradas []tar.Header, contenido string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	for _, h := range entradas {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(contenido))
		}
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = io.WriteString(w, contenido)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// «archivo bajar» deja un archivo o una carpeta sin escribir fuera de ella, sin enlaces y sin pisar nada.
func TestArchivoBajar(t *testing.T) {
	reg := func(n string, modo int64) tar.Header { return tar.Header{Typeflag: tar.TypeReg, Name: n, Mode: modo} }
	buena := tarDePrueba(t, []tar.Header{
		{Typeflag: tar.TypeDir, Name: "p-src-@7/", Mode: 0o755},
		reg("p-src-@7/a.go", 0o644),
		reg("p-src-@7/sub/run.sh", 0o755),
		{Typeflag: tar.TypeSymlink, Name: "p-src-@7/fuera", Linkname: "../../../etc/passwd"},
	}, "hola\n")
	cual := buena
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/tree") && r.URL.Query().Get("path") == "src":
			_, _ = io.WriteString(w, `{"tx":7,"path":"src","entries":[]}`)
		case strings.HasSuffix(r.URL.Path, "/tree"):
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid","message":"Es un archivo."}}`)
		case strings.HasSuffix(r.URL.Path, "/archive/@7.tar.gz"):
			_, _ = w.Write(cual)
		default:
			w.Header().Set("X-Jig-Tx", "7")
			_, _ = io.WriteString(w, "suelto\n")
		}
	}))
	defer srv.Close()
	cfg := conSesion(t, srv.URL)
	dir := t.TempDir()

	if code, out, errs := correr(cfg, "archivo", "bajar", "o/p", "src", "--en", dir); code != salidaBien || !strings.Contains(errs, "fuera") {
		t.Fatalf("carpeta: %d %q %q", code, out, errs)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "src", "sub", "run.sh")); err != nil || string(raw) != "hola\n" {
		t.Errorf("contenido: %q %v", raw, err)
	}
	if st, err := os.Stat(filepath.Join(dir, "src", "sub", "run.sh")); err != nil || st.Mode()&0o100 == 0 {
		t.Errorf("ejecutable: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "src", "fuera")); err == nil {
		t.Error("creó un enlace")
	}
	if code, _, _ := correr(cfg, "archivo", "bajar", "o/p", "src", "--en", dir); code != salidaUso {
		t.Errorf("pisar: %d", code)
	}
	if code, _, errs := correr(cfg, "archivo", "bajar", "o/p", "docs/b.md", "--en", dir); code != salidaBien {
		t.Errorf("archivo: %d %q", code, errs)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "b.md")); err != nil || string(raw) != "suelto\n" {
		t.Errorf("archivo suelto: %q %v", raw, err)
	}
	for _, mala := range []string{"../x", "a/../../x", ".git/config", "."} {
		if code, _, _ := correr(cfg, "archivo", "bajar", "o/p", mala, "--en", dir); code != salidaUso {
			t.Errorf("%q: %d", mala, code)
		}
	}

	// Un archivo comprimido que se sale de la carpeta, o que trae «.git», no deja nada.
	for _, mala := range []string{"p/../../fuera.txt", "p/.git/config", "p//etc/x"} {
		cual = tarDePrueba(t, []tar.Header{reg("p/ok", 0o644), reg(mala, 0o644)}, "x")
		otra := t.TempDir()
		if code, _, _ := correr(cfg, "archivo", "bajar", "o/p", "src", "--en", otra); code != salidaServidor {
			t.Errorf("%q: %d", mala, code)
		}
		if quedan, _ := os.ReadDir(otra); len(quedan) != 0 {
			t.Errorf("%q: quedó %v", mala, quedan)
		}
	}
	cual = buena[:len(buena)-6] // cortada
	otra := t.TempDir()
	if code, _, _ := correr(cfg, "archivo", "bajar", "o/p", "src", "--en", otra); code == salidaBien {
		t.Error("dio por buena una descarga cortada")
	}
	if quedan, _ := os.ReadDir(otra); len(quedan) != 0 {
		t.Errorf("cortada: quedó %v", quedan)
	}
}

package web

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestServeJH(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"install-jh.sh":          "#!/bin/sh\nJH_DEFAULT_VERSION='7-r2'\nJH_DEFAULT_BASE=''\n",
		"jh-linux-x86_64.tar.gz": "paquete",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	get := func(dir, path string) (int, string) {
		w := httptest.NewRecorder()
		serveJH(dir, "https://jighub.test/", next).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code, w.Body.String()
	}
	for path, want := range map[string]string{
		"/jh/install.sh":   "JH_DEFAULT_BASE='https://jighub.test/descargas/jh'",
		"/jh/version.json": `{"version":"7-r2"}`,
		"/descargas/jh/7-r2/jh-linux-x86_64.tar.gz": "paquete",
	} {
		if code, body := get(dir, path); code != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d %q", path, code, body)
		}
		if code, _ := get("", path); code != 404 {
			t.Errorf("apagado, %s: %d", path, code)
		}
	}
	for _, path := range []string{"/descargas/jh/6/jh-linux-x86_64.tar.gz", "/descargas/jh/7-r2/install-jh.sh"} {
		if code, _ := get(dir, path); code != 404 {
			t.Errorf("%s: %d", path, code)
		}
	}
	if code, _ := get(dir, "/proyectos"); code != http.StatusTeapot {
		t.Errorf("lo demás sigue su camino: %d", code)
	}
}

// Sin Caddy delante (Docker, Kubernetes), /install.sh no puede dar 404: es la orden de instalar jig que enseña la web.
func TestInstallShMandaAlInstaladorPublicadoDeJig(t *testing.T) {
	w := httptest.NewRecorder()
	serveJH("", "https://jighub.test", http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/install.sh", nil))
	if w.Code != http.StatusFound || w.Header().Get("Location") != jigInstaller {
		t.Errorf("%d %q", w.Code, w.Header().Get("Location"))
	}
}

// Instalado fuera del PATH, el instalador da la orden que lo arregla y la siguiente funciona tal como sale.
func TestInstaladorDeJHDiceComoSeguir(t *testing.T) {
	system := map[string]string{"linux": "linux", "darwin": "macos"}[runtime.GOOS]
	arch := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[runtime.GOARCH]
	if system == "" || arch == "" {
		t.Skip("el instalador es de macOS y Linux")
	}
	name := "jh-" + system + "-" + arch + ".tar.gz"
	var pkg bytes.Buffer
	zw := gzip.NewWriter(&pkg)
	tw := tar.NewWriter(zw)
	body := []byte("#!/bin/sh\necho jh\n")
	if err := tw.WriteHeader(&tar.Header{Name: "jh", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(tw.Close(), zw.Close()); err != nil {
		t.Fatal(err)
	}
	www, home := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(www, "9"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pkg.Bytes())
	for file, data := range map[string][]byte{name: pkg.Bytes(), name + ".sha256": []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")} {
		if err := os.WriteFile(filepath.Join(www, "9", file), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "../../scripts/release/install-jh.sh")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "SHELL=/bin/zsh", "JH_VERSION=9", "JH_DOWNLOAD_BASE=file://" + www}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, want := range []string{
		`>> ~/.zshrc && export PATH="$HOME/.local/bin:$PATH"`,
		"Ahora entra: " + filepath.Join(home, ".local", "bin", "jh") + " entrar",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}

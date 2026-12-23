package terminal

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func conVersion(t *testing.T, v string) {
	t.Helper()
	antes := Version
	Version = v
	t.Cleanup(func() { Version = antes })
}

func paquetePrueba(t *testing.T, contenido string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	for _, e := range [][2]string{{"../fuera", "malo"}, {"jh", contenido}} {
		if err := w.WriteHeader(&tar.Header{Name: e[0], Mode: 0o755, Size: int64(len(e[1])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, e[1]); err != nil {
			t.Fatal(err)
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

// publica sirve la versión y su paquete para este sistema; version «» es la publicación apagada.
func publica(t *testing.T, version *string, paquete []byte, suma string, preguntas *atomic.Int32) *httptest.Server {
	t.Helper()
	nombre, ok := paqueteDe(runtime.GOOS, runtime.GOARCH)
	if !ok {
		t.Skip("no se publica jh para este sistema")
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/user" && r.Header.Get("Authorization") != "" {
			t.Errorf("el token viajó a %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/v1/user":
			_, _ = io.WriteString(w, `{"handle":"bot","kind":"agent"}`)
		case rutaVersion:
			preguntas.Add(1)
			if *version == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			fmt.Fprintf(w, `{"version":%q}`, *version)
		case "/descargas/jh/" + *version + "/" + nombre:
			_, _ = w.Write(paquete)
		case "/descargas/jh/" + *version + "/" + nombre + ".sha256":
			fmt.Fprintf(w, "%s  %s\n", suma, nombre)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func actualizarCon(dir, programa string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"actualizar"}, Salida: &out, Errores: &errb, Programa: programa,
		Var: func(k string) string {
			if k == variableConfig {
				return dir
			}
			return ""
		}})
	return code, out.String(), errb.String()
}

func TestActualizar(t *testing.T) {
	paquete := paquetePrueba(t, "nuevo")
	h := sha256.Sum256(paquete)
	publicada := "12"
	var preguntas atomic.Int32
	srv := publica(t, &publicada, paquete, hex.EncodeToString(h[:]), &preguntas)
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	programa := filepath.Join(t.TempDir(), "jh")
	if err := os.WriteFile(programa, []byte("viejo"), 0o755); err != nil {
		t.Fatal(err)
	}
	queda := func(que, contenido string) {
		t.Helper()
		raw, err := os.ReadFile(programa)
		if err != nil || string(raw) != contenido {
			t.Errorf("%s: %q %v", que, raw, err)
		}
	}

	conVersion(t, "20")
	if code, out, _ := actualizarCon(dir, programa); code != 0 || !strings.Contains(out, "anterior") {
		t.Errorf("degradar: %d %s", code, out)
	}
	queda("degradar", "viejo")

	conVersion(t, "11")
	publicada = ""
	if code, _, errs := actualizarCon(dir, programa); code != salidaNoExiste || !strings.Contains(errs, "apagadas") {
		t.Errorf("apagada: %d %s", code, errs)
	}
	publicada = "12"
	if code, out, errs := actualizarCon(dir, programa); code != 0 || !strings.Contains(out, "de 11 a 12") {
		t.Fatalf("actualizar: %d %s %s", code, out, errs)
	}
	queda("actualizar", "nuevo")
}

func TestActualizarNoCambiaNadaSiLaSumaNoCasa(t *testing.T) {
	publicada := "12"
	var preguntas atomic.Int32
	srv := publica(t, &publicada, paquetePrueba(t, "nuevo"), strings.Repeat("0", 64), &preguntas)
	defer srv.Close()
	programa := filepath.Join(t.TempDir(), "jh")
	if err := os.WriteFile(programa, []byte("viejo"), 0o755); err != nil {
		t.Fatal(err)
	}
	conVersion(t, "11")
	if code, _, errs := actualizarCon(conSesion(t, srv.URL), programa); code != salidaServidor || !strings.Contains(errs, "SHA-256") {
		t.Errorf("suma: %d %s", code, errs)
	}
	if raw, _ := os.ReadFile(programa); string(raw) != "viejo" {
		t.Errorf("cambió: %q", raw)
	}
}

func TestAvisoDeVersionNueva(t *testing.T) {
	publicada := "2300-r1"
	var preguntas atomic.Int32
	srv := publica(t, &publicada, nil, "", &preguntas)
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	conVersion(t, "2300")
	for i := 0; i < 2; i++ {
		code, out, errs := correr(dir, "quien", "--json")
		if code != 0 || strings.Count(errs, "\n") != 1 || !strings.Contains(errs, "actualizar") || strings.Contains(out, "actualizar") {
			t.Errorf("aviso: %d %q %q", code, out, errs)
		}
	}
	if n := preguntas.Load(); n != 1 {
		t.Errorf("preguntó %d veces: se guarda", n)
	}
	Version = "dev"
	if _, _, errs := correr(dir, "quien"); errs != "" {
		t.Errorf("sin versión no avisa: %q", errs)
	}
	if !masNueva("v2", "1") || !masNueva("1.10", "1.9") || masNueva("9", "10") || masNueva("x", "1") {
		t.Error("orden de versiones")
	}
}

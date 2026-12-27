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

func TestVersionBajarComprueba(t *testing.T) {
	cuerpo := "contenido del archivo"
	suma := sha256.Sum256([]byte(cuerpo))
	nombre, huella := "p-v1.tar.gz", hex.EncodeToString(suma[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/descargar/") {
			_, _ = io.WriteString(w, cuerpo)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tag":"v1","assets":[{"name":"`+nombre+`","state":"ready","size":21,"sha256":"`+huella+`"}]}`)
	}))
	defer srv.Close()
	dir, destino := conSesion(t, srv.URL), t.TempDir()
	bajar := func() (int, string) {
		code, _, errs := correr(dir, "version", "bajar", "o/p", "v1", "--en", destino)
		return code, errs
	}
	quedan := func() int {
		l, _ := os.ReadDir(destino)
		return len(l)
	}

	// Huella que no coincide: no queda nada, ni el archivo a medias.
	buena := huella
	huella = strings.Repeat("0", 64)
	if code, errs := bajar(); code == 0 || quedan() != 0 || !strings.Contains(errs, huella) || !strings.Contains(errs, buena) {
		t.Fatalf("guardó algo que no coincide o no dijo las dos sumas: %d, %d archivos, %s", code, quedan(), errs)
	}
	huella = buena
	// Un nombre con ruta no se usa.
	nombre = "../fuera"
	if code, _ := bajar(); code == 0 || quedan() != 0 {
		t.Fatal("aceptó un nombre con ruta")
	}
	nombre = "p-v1.tar.gz"
	if code, errs := bajar(); code != 0 {
		t.Fatalf("bajar: %d %s", code, errs)
	}
	got, err := os.ReadFile(filepath.Join(destino, nombre))
	if err != nil || string(got) != cuerpo || quedan() != 1 {
		t.Fatalf("lo guardado: %q %v", got, err)
	}
	// No pisa.
	if code, _ := bajar(); code == 0 {
		t.Error("pisó un archivo que ya estaba")
	}
}

// Si a alguno le falta prepararse, se bajan los demás y no se sale con 0.
func TestBajarConElNombreDeUnProyectoDiceLaOrden(t *testing.T) {
	code, _, errs := correr(conSesion(t, "https://jighub.example.com"), "bajar", "no-hay-carpeta/web")
	if code != salidaUso || !strings.Contains(errs, "jh bajar web --dueno no-hay-carpeta") {
		t.Errorf("%d %s", code, errs)
	}
}

func TestVersionBajarConUnoSinPreparar(t *testing.T) {
	suma := sha256.Sum256([]byte("abc"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/descargar/") {
			_, _ = io.WriteString(w, "abc")
			return
		}
		_, _ = io.WriteString(w, `{"tag":"v1","assets":[{"name":"a.zip","state":"ready","size":3,"sha256":"`+hex.EncodeToString(suma[:])+`"},{"name":"b.zip","state":"pending"}]}`)
	}))
	defer srv.Close()
	destino := t.TempDir()
	code, out, errs := correr(conSesion(t, srv.URL), "version", "bajar", "o/p", "v1", "--en", destino)
	if code != salidaOtro || !strings.Contains(out, "a.zip") || !strings.Contains(errs, "Faltan 1") {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

// Tras un corte a mitad, repetir la orden baja lo que falta y deja en paz lo que ya llegó entero; lo distinto no se pisa. Y si
// el servidor no entrega, se dice por qué.
func TestVersionBajarSigueDondeQuedo(t *testing.T) {
	suma := func(s string) string { x := sha256.Sum256([]byte(s)); return hex.EncodeToString(x[:]) }
	caducada := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case caducada && strings.Contains(r.URL.Path, "/descargar/"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"ya no puedes ver ese proyecto"}}`)
		case strings.HasSuffix(r.URL.Path, "/a.zip"):
			_, _ = io.WriteString(w, "abc")
		case strings.HasSuffix(r.URL.Path, "/b.zip"):
			_, _ = io.WriteString(w, "defg")
		default:
			_, _ = io.WriteString(w, `{"tag":"v1","assets":[{"name":"a.zip","state":"ready","size":3,"sha256":"`+suma("abc")+`"},{"name":"b.zip","state":"ready","size":4,"sha256":"`+suma("defg")+`"}]}`)
		}
	}))
	defer srv.Close()
	dir, destino := conSesion(t, srv.URL), t.TempDir()
	if err := os.WriteFile(filepath.Join(destino, "a.zip"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := correr(dir, "version", "bajar", "o/p", "v1", "--en", destino)
	if got, err := os.ReadFile(filepath.Join(destino, "b.zip")); code != 0 || err != nil || string(got) != "defg" || !strings.Contains(out, "ya estaba") {
		t.Fatalf("no siguió donde quedó: %d %q %q %q %v", code, out, errs, got, err)
	}
	if err := os.WriteFile(filepath.Join(destino, "a.zip"), []byte("xyz"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs = correr(dir, "version", "bajar", "o/p", "v1", "--en", destino)
	if got, _ := os.ReadFile(filepath.Join(destino, "a.zip")); code == 0 || string(got) != "xyz" {
		t.Errorf("pisó un archivo distinto: %d %q %q", code, got, errs)
	}
	caducada = true
	code, _, errs = correr(dir, "version", "bajar", "o/p", "v1", "--en", t.TempDir())
	if code != salidaPermiso || !strings.Contains(errs, "ya no puedes ver ese proyecto") {
		t.Errorf("no dijo por qué: %d %q", code, errs)
	}
}

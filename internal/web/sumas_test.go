package web_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// La suma que publica jighub es la de lo que baja: el archivo suelto y el del código entero.
func TestSumaDeLasDescargas(t *testing.T) {
	e, _ := newDlEnv(t)
	for _, c := range []struct{ file, sum, name string }{
		{"/equipo/jig/descargar/@2.zip", "/equipo/jig/descargar/@2.zip.sha256", "jig-@2.zip"},
		{"/equipo/jig/descargar/@1.tar.gz", "/equipo/jig/descargar/@1.tar.gz.sha256", "jig-@1.tar.gz"},
		{"/equipo/jig/descargar/@2.zip?ruta=src", "/equipo/jig/descargar/@2.zip.sha256?ruta=src", "jig-src-@2.zip"},
		{"/equipo/jig/crudo/@2/src/main.go", "/equipo/jig/crudo/@2/src/main.go?suma=sha256", "main.go"},
	} {
		file := e.get(t, c.file)
		if file.Code != 200 {
			t.Fatalf("%s: %d", c.file, file.Code)
		}
		want := sha256.Sum256(file.Body.Bytes())
		got := e.get(t, c.sum)
		if got.Code != 200 || got.Body.String() != hex.EncodeToString(want[:])+"  "+c.name+"\n" {
			t.Errorf("%s: %d %q, quería la de %d bytes", c.sum, got.Code, got.Body.String(), file.Body.Len())
		}
		if ct := got.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") || got.Header().Get("ETag") == "" {
			t.Errorf("%s: %q %q", c.sum, ct, got.Header().Get("ETag"))
		}
	}
	// Las vistas de código ofrecen la suma, la orden para bajar lo que se mira y cómo trabajar en local.
	for url, want := range map[string][]string{
		"/equipo/jig/arbol/@2/":              {"/equipo/jig/descargar/@2.zip.sha256", "/equipo/jig/primeros-pasos", "jh archivos equipo/jig --cambio @2"},
		"/equipo/jig/arbol/@2/src":           {"jh archivo bajar equipo/jig src --cambio @2"},
		"/equipo/jig/archivo/@2/src/main.go": {"jh archivo ver equipo/jig src/main.go --cambio @2", "/equipo/jig/crudo/@2/src/main.go?suma=sha256"},
	} {
		page := body(e.get(t, url))
		for _, s := range want {
			if !strings.Contains(page, s) {
				t.Errorf("%s: falta %q", url, s)
			}
		}
	}
	if w := e.get(t, "/equipo/jig/descargar/@9.zip.sha256"); w.Code != 404 {
		t.Errorf("un @N que no existe: %d", w.Code)
	}
}

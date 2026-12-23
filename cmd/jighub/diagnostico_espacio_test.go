package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiagnosticoEspacioPorCarpeta(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "releases", "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, ruta := range []string{filepath.Join(dir, "releases", "a", "x"), filepath.Join(dir, "suelto")} {
		if err := os.WriteFile(ruta, make([]byte, 1<<20), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var b strings.Builder
	diagnosticoEspacio(context.Background(), &b, dir, nil, nil)
	for _, quiere := range []string{"Carpeta de datos, releases: 1.0 MB\n", "Carpeta de datos, archivos sueltos: 1.0 MB\n"} {
		if !strings.Contains(b.String(), quiere) {
			t.Errorf("falta %q:\n%s", quiere, b.String())
		}
	}
}

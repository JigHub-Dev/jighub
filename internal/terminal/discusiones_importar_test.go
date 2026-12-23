package terminal

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// De la exportación entera (o de su carpeta) solo se sube la de las discusiones.
func TestDiscusionImportarSoloSubeLasDiscusiones(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"discusiones/categorias.json":     "[]",
		"discusiones/3/discusion.json":    "{}",
		"discusiones/3/comentarios.jsonl": "",
		"discusiones/3/otra.txt":          "no",
		"codigo/main.go":                  "no",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"discusiones/3/comentarios.jsonl", "discusiones/3/discusion.json", "discusiones/categorias.json"}
	for _, from := range []string{dir, filepath.Join(dir, "discusiones")} {
		data, n, err := discusionesDe(from)
		if err != nil || n != 1 {
			t.Fatalf("%s: %d %v", from, n, err)
		}
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range z.File {
			got = append(got, f.Name)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q", from, got)
		}
	}
	if _, _, err := discusionesDe(filepath.Join(dir, "codigo")); err == nil {
		t.Error("una carpeta sin discusiones se rechaza")
	}
}

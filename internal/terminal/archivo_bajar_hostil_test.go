package terminal

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io/fs"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

// comprimido es un tar.gz con una entrada buena y, detrás, otra cabecera que declara size bytes sin traerlos.
func comprimido(t testing.TB, size int64) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "p/a", Size: 2, Mode: 0o644}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("a\n")); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "p/b", Size: size, Mode: 0o644}); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAbreCarpetaTamanoDeclarado(t *testing.T) {
	_, _, err := abreCarpeta(bytes.NewReader(comprimido(t, math.MaxInt64)), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "2 GiB") {
		t.Fatalf("esperaba el rechazo por tamaño: %v", err)
	}
}

func FuzzAbreCarpeta(f *testing.F) {
	f.Add(comprimido(f, 3))
	f.Add(comprimido(f, math.MaxInt64))
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		_, _, _ = abreCarpeta(bytes.NewReader(data), dir)
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && !d.Type().IsRegular() {
				t.Errorf("quedó algo que no es archivo ni carpeta: %s", p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

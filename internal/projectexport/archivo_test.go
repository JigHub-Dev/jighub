package projectexport

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"codigo/a/b.txt":   "codigo/a/b.txt",
		"wiki/-/imagen/x":  "wiki/-/imagen/x",
		"codigo/.env":      "codigo/.env",
		"codigo/a\\b":      "codigo/a_b",
		"codigo/a\nb":      "codigo/a_b",
		"codigo/\xff.bin":  "codigo/_.bin",
		"codigo/ñandú.txt": "codigo/ñandú.txt",
	} {
		if got, ok := cleanName(in); !ok || got != want {
			t.Errorf("cleanName(%q) = %q, %v; se esperaba %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "/etc/passwd", "codigo/../x", "..", "codigo/.. /x", "codigo/.../x", "codigo//x", "codigo/", "codigo/./x"} {
		if got, ok := cleanName(in); ok {
			t.Errorf("cleanName(%q) se aceptó como %q", in, got)
		}
	}
}

func TestBundleNoRepiteNiSeSale(t *testing.T) {
	var buf bytes.Buffer
	b := newBundle(&buf, 1<<20, time.Now())
	for _, name := range []string{"a/x.txt", "a/x.txt", "../fuera"} {
		if err := b.text(name, "hola"); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, "|"); got != "a/x.txt|a/x (2).txt" {
		t.Errorf("entradas: %s", got)
	}
}

func TestBundleCortaEnElTope(t *testing.T) {
	b := newBundle(io.Discard, 100, time.Now())
	w, _, _, err := b.create("grande", zip.Store, false)
	if err == nil {
		_, err = w.Write(bytes.Repeat([]byte("a"), 1<<20))
	}
	if err == nil {
		err = b.zw.Close()
	}
	if !errors.Is(err, errTooBig) || !b.cw.over {
		t.Fatalf("se esperaba el tope: %v", err)
	}
}

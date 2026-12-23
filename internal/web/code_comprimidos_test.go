package web_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"testing"
)

func TestVisorComprimido(t *testing.T) {
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	for _, name := range []string{"docs/leeme.txt", "<script>.js"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("hola"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "bin/jig", Mode: 0o755, Size: 3, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte("abc"))
	_ = tw.Close()
	_ = gz.Close()

	e := newVisoresEnv(t, map[string][]byte{"a.zip": z.Bytes(), "b.tar.gz": tgz.Bytes(), "mal.zip": []byte("PK\x03\x04roto\x00")})
	const url = "/equipo/jig/archivo/"
	body := expect(t, e.get(t, url+"a.zip"), 200, "docs/leeme.txt", "2 entradas", "&lt;script&gt;.js")
	mustNotContain(t, "los nombres van escapados", body, "<script>.js")
	expect(t, e.get(t, url+"b.tar.gz"), 200, "bin/jig", "1 entrada")
	// Uno roto se queda como binario.
	body = expect(t, e.get(t, url+"mal.zip"), 200)
	mustNotContain(t, "roto", body, "Tamaño sin comprimir")
}

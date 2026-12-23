package packages

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSplitPublishSacaElArchivoAlVuelo(t *testing.T) {
	content := bytes.Repeat([]byte("jighub?>~"), 9000)
	// npm escribe base64 estándar; `\/` es un escape válido de JSON.
	encoded := strings.ReplaceAll(base64.StdEncoding.EncodeToString(content), "/", `\/`)
	doc := `{"name":"@equipo/x","n":1.5,"ok":true,"v":null,"a":[],"o":{},"t":"con \"comillas\" y {llaves}",` +
		`"_attachments":{"x-1.0.0.tgz":{"content_type":"application/octet-stream","data":"` + encoded + `","length":81000}}}`
	var got []byte
	var name string
	out, err := SplitPublish(strings.NewReader(doc), func(n string, r io.Reader) error {
		name = n
		var err error
		got, err = io.ReadAll(r)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if name != "x-1.0.0.tgz" || !bytes.Equal(got, content) {
		t.Fatalf("archivo %q de %d bytes", name, len(got))
	}
	if len(out) > 400 || !bytes.Contains(out, []byte(`"data":""`)) || !bytes.Contains(out, []byte(`"t":"con \"comillas\" y {llaves}"`)) {
		t.Fatalf("documento: %s", out)
	}
}

func TestSplitPublishRechaza(t *testing.T) {
	drain := func(_ string, r io.Reader) error { _, err := io.Copy(io.Discard, r); return err }
	for name, doc := range map[string]string{
		"cortado":         `{"a":`,
		"sin valor":       `{"a" 1}`,
		"muy hondo":       strings.Repeat("[", 200) + strings.Repeat("]", 200),
		"metadatos":       `{"a":"` + strings.Repeat("x", maxSkeleton) + `"}`,
		"base64 roto":     `{"_attachments":{"a.tgz":{"data":"@@@@"}}}`,
		"adjunto sin fin": `{"_attachments":{"a.tgz":{"data":"QUJD`,
	} {
		if _, err := SplitPublish(strings.NewReader(doc), drain); err == nil {
			t.Errorf("%s: se aceptó", name)
		}
	}
}

func tgz(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, h := range entries {
		body := h.Linkname
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Typeflag == tar.TypeReg {
			h.Linkname, h.Size = "", int64(len(body))
		} else {
			body = ""
		}
		h.Mode, h.ModTime = 0o644, time.Unix(0, 0)
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// En estas pruebas Linkname lleva el contenido del archivo normal.
func file(name, content string) tar.Header { return tar.Header{Name: name, Linkname: content} }

func TestInspectNPM(t *testing.T) {
	ok := tgz(t, file("package/package.json", `{"name":"@equipo/x","version":"1.0.0"}`), file("package/README.md", "# x"))
	got, err := InspectNPM(bytes.NewReader(ok))
	if err != nil || got.Readme != "# x" || got.Manifest["name"] != "@equipo/x" {
		t.Fatalf("%+v %v", got, err)
	}
	manifest := file("package/package.json", `{}`)
	for name, entries := range map[string][]tar.Header{
		"sin package.json": {file("package/a", "1")},
		"sale fuera":       {manifest, file("package/../../etc/passwd", "1")},
		"absoluta":         {manifest, file("/etc/passwd", "1")},
		"enlace":           {manifest, {Name: "package/l", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}},
		"dos carpetas":     {manifest, file("otra/a", "1")},
		"dos manifiestos":  {manifest, manifest},
		"pisa en macOS":    {manifest, file("package/Package.json", `{}`)},
		"pisa en Windows":  {manifest, file("package/package.json.", `{}`)},
	} {
		if _, err := InspectNPM(bytes.NewReader(tgz(t, entries...))); err == nil {
			t.Errorf("%s: se aceptó", name)
		}
	}
	big := tgz(t, manifest, file("package/a", strings.Repeat("0", 1<<20)))
	if _, err := inspect(bytes.NewReader(big), 10, 64<<10); err == nil {
		t.Error("una bomba de descompresión pasó el tope")
	}
	if _, err := inspect(bytes.NewReader(ok), 1, MaxUnpacked); err == nil {
		t.Error("más archivos que el tope")
	}
	if _, err := InspectNPM(strings.NewReader("no es gzip")); err == nil {
		t.Error("aceptó algo que no es gzip")
	}
}

func TestCleanManifest(t *testing.T) {
	raw, err := CleanManifest(map[string]any{"name": "x", "_token": "s", "dist": "d", "readme": "r", "scripts": map[string]any{"postinstall": "rm"}}, false)
	if err != nil || string(raw) != `{"hasInstallScript":true,"name":"x","scripts":{"postinstall":"rm"}}` {
		t.Fatalf("%s %v", raw, err)
	}
	if _, err := CleanManifest(map[string]any{"a": "\x00"}, false); err == nil {
		t.Error("jsonb no admite el carácter nulo")
	}
}

func TestVersionesNombresYEtiquetas(t *testing.T) {
	order := []string{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.2.0", "1.10.0", "2.0.0"}
	for i := 1; i < len(order); i++ {
		if CompareSemver(order[i-1], order[i]) != -1 || CompareSemver(order[i], order[i-1]) != 1 {
			t.Errorf("%s debe ir antes que %s", order[i-1], order[i])
		}
	}
	for _, v := range []string{"1", "1.0", "v1.0.0", "01.0.0", "1.0.0 ", "latest", ""} {
		if ValidSemver(v) {
			t.Errorf("%q no es semver", v)
		}
	}
	for _, n := range []string{"", "Mayus", ".x", "_x", "a/b", "a..b", "a b"} {
		if ValidName(NPM, n) {
			t.Errorf("nombre %q aceptado", n)
		}
	}
	for tag, want := range map[string]bool{"latest": true, "beta": true, "v2": false, "1.0": false, "a b": false} {
		if ValidTag(tag) != want {
			t.Errorf("etiqueta %q", tag)
		}
	}
}

func TestExcessNoTocaLasEtiquetadas(t *testing.T) {
	vs := []Version{{Version: "4"}, {Version: "3", Retracted: time.Now()}, {Version: "2", Tags: []string{"estable"}}, {Version: "1"}, {Version: "0"}}
	if got := Excess(vs, 1); !slices.Equal(got, []string{"1", "0"}) {
		t.Fatalf("%v", got)
	}
	vs[3].Trashed = time.Now()
	if got := Excess(vs, 1); !slices.Equal(got, []string{"0"}) {
		t.Fatalf("lo de la papelera no cuenta ni se borra: %v", got)
	}
	if got := Excess(vs, 0); got != nil {
		t.Fatalf("0 las conserva todas: %v", got)
	}
}

func TestDoomedAlQuitarUnaEtiqueta(t *testing.T) {
	vs := []Version{{Version: "3", Tags: []string{"latest"}}, {Version: "2"}, {Version: "1", Tags: []string{"estable"}}}
	if got := doomed(vs, retag(vs, "", "estable"), 1); !slices.Equal(got, []string{"1"}) {
		t.Fatalf("quitar: %v", got)
	}
	if got := doomed(vs, retag(vs, "2", "latest"), 1); got != nil {
		t.Fatalf("latest atrás con sitio: %v", got)
	}
	if got := doomed(vs, retag(vs, "", "estable"), 0); got != nil {
		t.Fatalf("sin regla: %v", got)
	}
	if !slices.Equal(vs[2].Tags, []string{"estable"}) {
		t.Fatalf("retag tocó el original: %v", vs)
	}
}

// Con binding.gyp npm compila al instalar, sin que el package.json lo diga.
func TestInspectNPMBindingGyp(t *testing.T) {
	got, err := InspectNPM(bytes.NewReader(tgz(t, file("package/package.json", `{"name":"x"}`), file("package/binding.gyp", "{}"))))
	if err != nil || !got.Gyp {
		t.Fatalf("%+v %v", got, err)
	}
	raw, err := CleanManifest(got.Manifest, got.Gyp)
	if err != nil || string(raw) != `{"hasInstallScript":true,"name":"x"}` {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestKeptVersions(t *testing.T) {
	known := []string{"1.0.0", "1.1.0", "2.0.0"}
	doc := `{"readme":"x","versions":{"1.0.0":{"a":[{},{"b":[1,2]}]},"9.9.9":{},"2.0.0":null},"time":{"1.1.0":"hoy"}}`
	kept, err := KeptVersions(strings.NewReader(doc), known)
	if err != nil || len(kept) != 2 || !kept["1.0.0"] || !kept["2.0.0"] {
		t.Fatalf("%v %v", kept, err)
	}
	for _, bad := range []string{``, `[]`, `{}`, `{"versions":null}`, `{"versions":{"1.0.0":`, `{"versions":{}`,
		`{"versions":{"1.0.0":` + strings.Repeat("[", 200) + strings.Repeat("]", 200) + `}}`} {
		if _, err := KeptVersions(strings.NewReader(bad), known); err == nil {
			t.Errorf("aceptó %.40q", bad)
		}
	}
}

func TestElErrorSinCodigoTomaElDeSuEstado(t *testing.T) {
	for estado, quiere := range map[int]string{401: "unauthorized", 403: "forbidden", 404: "not_found", 409: "conflict", 422: "invalid_request", 429: "rate_limited", 502: "upstream"} {
		if _, code, _ := Classify(&Error{Status: estado, Msg: "No."}); code != quiere {
			t.Errorf("%d: %q", estado, code)
		}
	}
	if _, code, _ := Classify(&Error{Status: 403, Code: "suspended", Msg: "No."}); code != "suspended" {
		t.Errorf("el propio manda: %q", code)
	}
}

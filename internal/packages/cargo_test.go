package packages

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type crateEntry struct {
	name, body string
	kind       byte
}

func crateArchive(t *testing.T, entries ...crateEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.kind != 0 {
			h.Typeflag, h.Size, h.Linkname = e.kind, 0, "/etc/passwd"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return b.Bytes()
}

// El .crate es hostil: nada sale de su carpeta, nada sustituye a Cargo.toml, no se anuncia otro nombre y descomprimir tiene tope.
func TestCrateHostil(t *testing.T) {
	manifest := crateEntry{name: "a-1.0.0/Cargo.toml", body: "[package]\nname = \"a\"\nversion = \"1.0.0\"\n"}
	if _, err := InspectCrate(bytes.NewReader(crateArchive(t, manifest)), "a", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	for what, entries := range map[string][]crateEntry{
		"fuera de su carpeta": {manifest, {name: "b-1.0.0/x", body: "x"}},
		"sube con ..":         {manifest, {name: "a-1.0.0/../../x", body: "x"}},
		"ruta absoluta":       {manifest, {name: "/etc/x", body: "x"}},
		"enlace":              {manifest, {name: "a-1.0.0/l", kind: tar.TypeSymlink}},
		"dos Cargo.toml":      {manifest, manifest},
		"otra capitalización": {manifest, {name: "a-1.0.0/cargo.TOML", body: "x"}},
		"sin Cargo.toml":      {{name: "a-1.0.0/x", body: "x"}},
		"otro nombre":         {{name: "a-1.0.0/Cargo.toml", body: "[package]\nname = \"z\"\nversion = \"1.0.0\"\n"}},
		"Cargo.toml enorme":   {{name: "a-1.0.0/Cargo.toml", body: manifest.body + "#" + strings.Repeat("x", MaxCargoTOML)}},
	} {
		if _, err := InspectCrate(bytes.NewReader(crateArchive(t, entries...)), "a", "1.0.0"); err == nil {
			t.Errorf("%s: se aceptó", what)
		}
	}
	bomb := crateArchive(t, manifest, crateEntry{name: "a-1.0.0/cero", body: strings.Repeat("\x00", 1<<20)})
	if _, err := inspectCrate(bytes.NewReader(bomb), "a", "1.0.0", MaxTarEntries, 64<<10); err == nil {
		t.Error("una bomba de descompresión pasó el tope")
	}
	if _, err := inspectCrate(bytes.NewReader(bomb), "a", "1.0.0", 1, MaxUnpacked); err == nil {
		t.Error("pasó el tope de archivos")
	}
}

// Un Cargo.toml dentro del tope no puede tener al servidor minutos ocupado (le pasa a otros lectores de TOML con claves muy
// anidadas).
func TestCrateTOMLHostilNoAtasca(t *testing.T) {
	const head = "[package]\nname = \"a\"\nversion = \"1.0.0\"\n"
	n := MaxCargoTOML - 200
	for what, body := range map[string]string{
		"claves con puntos": head + strings.Repeat("a.", n/2) + "a=1\n",
		"tabla con puntos":  head + "[" + strings.Repeat("a.", n/2) + "a]\n",
		"arreglos":          head + "a=" + strings.Repeat("[", n),
		"tablas en línea":   head + "a=" + strings.Repeat("{b=", n/3),
	} {
		start := time.Now()
		_, _ = InspectCrate(bytes.NewReader(crateArchive(t, crateEntry{name: "a-1.0.0/Cargo.toml", body: body})), "a", "1.0.0")
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: %v", what, d)
		}
	}
}

// Lo anunciado al índice son las dependencias y features del archivo, y la sintaxis nueva va en `features2`.
func TestCrateIndiceDiceLoDelArchivo(t *testing.T) {
	doc := `[package]
name = "a"
version = "1.0.0"
[dependencies.otra]
package = "serde"
version = "1"
optional = true
[target."cfg(unix)".dev-dependencies]
libc = "0.2"
[features]
x = ["dep:otra"]
y = []
`
	crate, err := InspectCrate(bytes.NewReader(crateArchive(t, crateEntry{name: "a-1.0.0/Cargo.toml", body: doc})), "a", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	var meta CargoMeta
	const good = `{"name":"a","vers":"1.0.0","features":{"x":["dep:otra"],"y":[]},"deps":[
		{"name":"serde","explicit_name_in_toml":"otra","version_req":"^1","optional":true,"default_features":true,"registry":"https://github.com/rust-lang/crates.io-index"},
		{"name":"libc","version_req":"^0.2","target":"cfg(unix)","kind":"dev","default_features":true}]}`
	if err := json.Unmarshal([]byte(good), &meta); err != nil {
		t.Fatal(err)
	}
	raw, err := CargoManifest(meta, crate)
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Index cargoIndexData }
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	i := out.Index
	if i.V != 2 || len(i.Features2["x"]) != 1 || i.Features["y"] == nil || len(i.Deps) != 2 || i.Deps[0].Name != "otra" || *i.Deps[0].Package != "serde" {
		t.Errorf("índice: %s", raw)
	}
	meta.Deps = meta.Deps[:1]
	if _, err := CargoManifest(meta, crate); err == nil {
		t.Error("se aceptó anunciar menos dependencias de las que trae el archivo")
	}
}

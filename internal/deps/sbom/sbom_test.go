package sbom

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"testing"
	"time"

	"jighub/internal/deps/lockfile"
)

var doc = Doc{
	Project: "demo",
	Tx:      42,
	Created: time.Date(2026, 12, 22, 10, 0, 0, 5, time.UTC),
	Packages: []lockfile.Package{
		{Ecosystem: "npm", Name: "@s/a", Version: "1.0.0", Direct: true, Requires: []string{"b@2.0.0", "no-esta@1"}},
		{Ecosystem: "npm", Name: "b", Version: "2.0.0", Dev: true},
		{Ecosystem: "npm", Name: "b", Version: "2.0.0"}, // repetido desde otro archivo, no de desarrollo
		{Ecosystem: "Go", Name: "github.com/x/y", Version: "1.2.3", Direct: true, Dev: true},
		{Ecosystem: "Maven", Name: "g.h:art", Version: "1+2"},
	},
}

func TestPURL(t *testing.T) {
	var got []string
	for _, c := range components(doc.Packages) {
		got = append(got, c.purl)
	}
	want := []string{
		"pkg:golang/github.com/x/y@v1.2.3",
		"pkg:maven/g.h/art@1%2B2",
		"pkg:npm/%40s/a@1.0.0",
		"pkg:npm/b@2.0.0",
	}
	if !slices.Equal(got, want) {
		t.Errorf("purl = %q", got)
	}
}

func decode(t *testing.T, write func(io.Writer, Doc) error) map[string]any {
	t.Helper()
	var first, second bytes.Buffer
	if err := write(&first, doc); err != nil {
		t.Fatal(err)
	}
	if err := write(&second, doc); err != nil {
		t.Fatal(err)
	}
	if first.String() != second.String() {
		t.Error("la salida no es determinista")
	}
	var out map[string]any
	if err := json.Unmarshal(first.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSPDX(t *testing.T) {
	out := decode(t, SPDX)
	if out["spdxVersion"] != "SPDX-2.3" || out["name"] != "demo@42" {
		t.Errorf("cabecera: %v %v", out["spdxVersion"], out["name"])
	}
	if n := len(out["packages"].([]any)); n != 5 { // el proyecto y cuatro
		t.Errorf("%d paquetes", n)
	}
	var got []string
	for _, r := range out["relationships"].([]any) {
		m := r.(map[string]any)
		got = append(got, m["spdxElementId"].(string)+" "+m["relationshipType"].(string)+" "+m["relatedSpdxElement"].(string))
	}
	want := []string{
		"SPDXRef-DOCUMENT DESCRIBES SPDXRef-Project",
		"SPDXRef-Package-1 DEV_DEPENDENCY_OF SPDXRef-Project",
		"SPDXRef-Project DEPENDS_ON SPDXRef-Package-3",
		"SPDXRef-Package-3 DEPENDS_ON SPDXRef-Package-4",
	}
	if !slices.Equal(got, want) {
		t.Errorf("relaciones = %q", got)
	}
}

func TestCycloneDX(t *testing.T) {
	out := decode(t, CycloneDX)
	if out["bomFormat"] != "CycloneDX" || out["specVersion"] != "1.5" {
		t.Errorf("cabecera: %v %v", out["bomFormat"], out["specVersion"])
	}
	components := out["components"].([]any)
	if len(components) != 4 {
		t.Fatalf("%d componentes", len(components))
	}
	maven := components[1].(map[string]any)
	if maven["group"] != "g.h" || maven["name"] != "art" {
		t.Errorf("maven = %v", maven)
	}
	if b := components[3].(map[string]any); b["scope"] != "required" {
		t.Errorf("b = %v", b)
	}
	if n := len(out["dependencies"].([]any)); n != 5 {
		t.Errorf("%d dependencias", n)
	}
}

func TestEmpty(t *testing.T) {
	for _, write := range []func(io.Writer, Doc) error{SPDX, CycloneDX} {
		var b bytes.Buffer
		if err := write(&b, Doc{Project: "vacío"}); err != nil {
			t.Fatal(err)
		}
		if !json.Valid(b.Bytes()) || bytes.Contains(b.Bytes(), []byte("null")) {
			t.Errorf("salida: %s", b.String())
		}
	}
}

// Lo que falta en la lista va escrito dentro del documento.
func TestNotaDeLoQueFalta(t *testing.T) {
	d := Doc{Project: "demo", Tx: 1, Created: doc.Created, Note: "Lista incompleta."}
	for _, write := range []func(io.Writer, Doc) error{SPDX, CycloneDX} {
		var b bytes.Buffer
		if err := write(&b, d); err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(b.Bytes(), []byte("Lista incompleta.")) {
			t.Errorf("sin la nota: %s", b.String())
		}
	}
}

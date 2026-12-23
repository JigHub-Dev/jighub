package resumenrev

import "testing"

func TestAreaDeCadaArchivo(t *testing.T) {
	for path, want := range map[string]string{
		"internal/web/server.go":      AreaProgram,
		"migrations/00001_base.sql":   AreaProgram,
		"go.sum":                      AreaProgram,
		"api/spec/openapi.yaml":       AreaProgram,
		"Makefile":                    AreaProgram,
		"internal/web/server_test.go": AreaTests,
		"web/test/entero.test.mjs":    AreaTests,
		"internal/x/testdata/a.json":  AreaTests,
		"tests/fixtures/datos.csv":    AreaTests,
		"README.md":                   AreaDocs,
		"LICENSE":                     AreaDocs,
		"docs/openapi.json":           AreaDocs,
		"docs/ejemplo.go":             AreaProgram,
	} {
		if got := Area(path); got != want {
			t.Errorf("Area(%q) = %q, quería %q", path, got, want)
		}
	}
}

func TestAreaDeUnCambio(t *testing.T) {
	for _, c := range []struct {
		paths []string
		want  string
	}{
		{nil, ""},
		{[]string{"README.md"}, AreaDocs},
		{[]string{"README.md", "a_test.go"}, AreaTests},
		{[]string{"a_test.go", "README.md"}, AreaTests},
		{[]string{"a_test.go", "a.go", "README.md"}, AreaProgram},
	} {
		if got := AreaOf(c.paths); got != c.want {
			t.Errorf("AreaOf(%v) = %q, quería %q", c.paths, got, c.want)
		}
	}
	if !InArea("", AreaProgram) || InArea("", AreaDocs) || !InArea(AreaTests, AreaTests) {
		t.Error("lo que no se sabe de qué es cuenta como programa, y solo como programa")
	}
}

package openapi

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// yaml.v3 compara cada clave de un mapa con las demás: un mapa desmedido no se decodifica.
func TestMapaDesmedido(t *testing.T) {
	var b strings.Builder
	b.WriteString("openapi: 3.0.0\npaths:\n")
	for i := range maxMapKeys + 1 {
		b.WriteString("  /p" + strconv.Itoa(i) + ": {}\n")
	}
	if _, err := Parse([]byte(b.String())); !errors.Is(err, ErrNotAPI) {
		t.Fatalf("se leyó: %v", err)
	}
}

// Cientos de operaciones que comparten por referencia una lista enorme no la recorren entera cada vez.
func TestListasCompartidas(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"openapi":"3.0.0","x":{"parameters":[` + strings.Repeat("{},", 100_000) + `{}],"get":{"responses":{`)
	for i := range 5000 {
		b.WriteString(`"` + strconv.Itoa(i) + `":{},`)
	}
	b.WriteString(`"z":{}}}},"paths":{`)
	for i := range maxOps {
		b.WriteString(`"/p` + strconv.Itoa(i) + `":{"$ref":"#/x"},`)
	}
	b.WriteString(`"/z":{}}}`)
	d, err := Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !d.Cut || d.Ops != maxOps {
		t.Fatalf("recortado %v con %d operaciones", d.Cut, d.Ops)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(sample))
	f.Add([]byte(`{"swagger":"2.0","paths":{"/a":{"$ref":"#/paths/~1a","get":{"parameters":[{"in":"body","name":"b","schema":{"allOf":[{"type":["array"],"items":{"enum":[1]}}]}}]}}}}`))
	f.Add([]byte("openapi: 3\npaths:\n  ? !!binary //79\n  : {get: {summary: !!binary //////}}\n"))
	f.Add([]byte("openapi: 3\ndefinitions: &a {x: *a}\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if d, err := Parse(data); err == nil && d.Ops > maxOps {
			t.Fatalf("%d operaciones", d.Ops)
		}
		_, _ = Markdown(data)
	})
}

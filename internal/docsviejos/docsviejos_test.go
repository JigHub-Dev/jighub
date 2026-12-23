package docsviejos

import (
	"slices"
	"testing"
	"time"
)

func TestRutasNombradas(t *testing.T) {
	text := "Ver `internal/a.go:12`, [b](../cmd/b.go#L3) y https://otra.example/x/y/internal/no.go.\n" +
		"En la web: https://jh.example/acme/api/archivo/@40/internal/c.go — y go.mod."
	var got [][]string
	for _, m := range Mentions(text, "docs/guia.md", "/acme/api") {
		got = append(got, m)
	}
	// «../cmd/b.go» desde la raíz no puede ser una ruta del proyecto: queda solo la relativa.
	want := [][]string{{"docs/internal/a.go", "internal/a.go"}, {"cmd/b.go"}, {"internal/c.go"}, {"docs/go.mod", "go.mod"}}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("%d: %q, se esperaba %q", i, got[i], want[i])
		}
	}
}

func TestSoloLoQueCambioDespues(t *testing.T) {
	then := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	files := map[string]File{"a.go": {Tx: 5, At: then.Add(time.Hour)}, "b.go": {Tx: 2, At: then.Add(-time.Hour)},
		"c.md": {Tx: 9, At: then.Add(time.Hour)}, "d.go": {Tx: 7, At: then.Add(time.Hour), Deleted: true}}
	got := Newer([]Mention{{"a.go"}, {"b.go"}, {"c.md"}, {"no.go"}, {"d.go"}, {"a.go"}}, "", files, func(f File) bool { return f.At.After(then) })
	if len(got) != 2 || got[0].Path != "d.go" || !got[0].Deleted || got[1].Path != "a.go" {
		t.Fatalf("%+v", got)
	}
}

package comparar_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/comparar"
)

// Un archivo movido que además cambió sale como uno solo, con su diff contra la ruta de antes.
func TestCompararMovidoQueCambio(t *testing.T) {
	old := "package a\n\nfunc Uno() int {\n\treturn 1\n}\n\nfunc Dos() int {\n\treturn 2\n}\n\nfunc Tres() int {\n\treturn 3\n}\n"
	now := strings.Replace(old, "return 2", "return 22", 1)
	other := "# Otro\n\nNada que ver con lo de antes, pero con tamaño de sobra para leerlo.\n"
	r := &repos{files: map[string]map[string]file{
		"base": {"viejo/a.go": {old, 1}},
		"head": {"nuevo/a.go": {now, 2}, "LEEME.md": {other, 2}},
	}}
	p := pair(target("base"), target("head"))
	res, err := comparar.Walk(context.Background(), r, p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Edited != 1 || res.Added != 1 || res.Removed != 0 || res.Renamed != 0 || len(res.Files) != 2 {
		t.Fatalf("%+v", res)
	}
	moved := res.Files[1]
	if moved.Op != comparar.OpRename || !moved.Edited || moved.OldPath != "viejo/a.go" {
		t.Fatalf("%+v", moved)
	}
	diffs, err := comparar.Diffs(context.Background(), r, p, res.Files)
	if err != nil {
		t.Fatal(err)
	}
	d := diffs[1]
	if d.Op != comparar.OpRename || d.OldPath != "viejo/a.go" || d.Added != 1 || d.Removed != 1 {
		t.Fatalf("%+v", d)
	}
}

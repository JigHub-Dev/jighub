package projectexport

import (
	"testing"

	"jighub/internal/store"
	"jighub/internal/udiff"
)

// Lo creado, borrado y movido de una propuesta exportada vuelve a leerse como tal: sin las cabeceras de git, crear fallaba al
// aplicarlo y borrar dejaba el archivo vacío.
func TestCambiosDiffSeVuelveALeer(t *testing.T) {
	text := ""
	for _, c := range []store.ListProposalChangesRow{
		{Path: "nuevo.txt", Op: "add", NewHash: "a", Diff: "@@ -0,0 +1 @@\n+a\n", Added: 1},
		{Path: "viejo.txt", Op: "delete", BaseHash: "b", Diff: "@@ -1 +0,0 @@\n-b\n", Removed: 1},
		{Path: "b.txt", OldPath: "a.txt", Op: "rename", BaseHash: "c", NewHash: "c"},
		{Path: "vacio.txt", Op: "add", NewHash: emptyHash},
		{Path: "grande.bin", Op: "modify", BaseHash: "d", NewHash: "e", IsBinary: true},
		{Path: "enorme.txt", Op: "modify", BaseHash: "f", NewHash: "g"},
	} {
		text += gitDiff(c)
	}
	got, err := udiff.ParsePatch(text)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		path, op string
		binary   bool
	}{{"nuevo.txt", "add", false}, {"viejo.txt", "delete", false}, {"b.txt", "rename", false}, {"vacio.txt", "add", false},
		{"grande.bin", "modify", true}, {"enorme.txt", "modify", true}}
	if len(got) != len(want) {
		t.Fatalf("%d archivos: %+v\n%s", len(got), got, text)
	}
	for i, w := range want {
		if got[i].Path != w.path || got[i].Op != w.op || got[i].Binary != w.binary {
			t.Errorf("%d: %s %s %v, se esperaba %s %s %v", i, got[i].Op, got[i].Path, got[i].Binary, w.op, w.path, w.binary)
		}
	}
}

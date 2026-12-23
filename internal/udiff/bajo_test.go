package udiff

import (
	"testing"

	"jighub/internal/jigd"
)

func TestSoloLoDeUnaRuta(t *testing.T) {
	files := []jigd.FileDiff{{Path: "src/a.go"}, {Path: "srcfoo"}, {Path: "lib/b.go", OldPath: "src/b.go"}, {Path: "src"}}
	got := Under(files, "src")
	if len(got) != 3 || got[0].Path != "src/a.go" || got[1].Path != "lib/b.go" || got[2].Path != "src" {
		t.Errorf("bajo src: %v", got)
	}
	if len(Under(files, "")) != len(files) || len(Under(files, "nada")) != 0 {
		t.Error("sin ruta van todos; una que no está, ninguno")
	}
}

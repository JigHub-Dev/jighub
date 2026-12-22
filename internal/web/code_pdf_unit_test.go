package web

import (
	"testing"

	"jighub/internal/jigd"
)

func TestFileViewMemory(t *testing.T) {
	small := jigd.CatInfo{Kind: "file", Size: 1 << 10}
	for name, got := range map[string]int64{
		"código":            fileViewMemory("a.go", small, false),
		"tabla como código": fileViewMemory("a.csv", small, true),
		"enlace":            fileViewMemory("a.csv", jigd.CatInfo{Kind: "symlink"}, false),
		"cuaderno enorme":   fileViewMemory("a.ipynb", jigd.CatInfo{Kind: "file", Size: maxNotebookBytes + 1}, false),
	} {
		if got != 0 {
			t.Errorf("%s: apartaba %d", name, got)
		}
	}
	// De un CSV solo se lee el primer MB: lo apartado no crece más.
	if a, b := fileViewMemory("a.CSV", jigd.CatInfo{Kind: "file", Size: maxViewBytes}, false), fileViewMemory("a.tsv", jigd.CatInfo{Kind: "file", Size: 1 << 30}, false); a == 0 || a != b {
		t.Errorf("tabla: %d y %d", a, b)
	}
	if fileViewMemory("a.ipynb", small, false) == 0 {
		t.Error("un cuaderno aparta memoria")
	}
}

func TestFirstRunes(t *testing.T) {
	if got, cut := firstRunes("añob", 2); got != "añ" || !cut {
		t.Errorf("corte: %q %v", got, cut)
	}
	if got, cut := firstRunes("añ", 2); got != "añ" || cut {
		t.Errorf("justo: %q %v", got, cut)
	}
}

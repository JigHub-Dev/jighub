package reemplazo

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/jigd"
)

type mapSource map[string]string

func (m mapSource) ReadFile(_ context.Context, _ string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	return []byte(m[path]), jigd.CatInfo{}, nil
}

// El texto en latin1 no se cambia, pero se nombra; los binarios solo se cuentan. Igual si el índice ya los había apartado.
func TestNombraLoQueNoEstaEnUTF8(t *testing.T) {
	src := mapSource{"bien.txt": "viejo\n", "latin1.txt": "a\xf1o viejo\n", "foto.png": "\x89PNG\x00viejo"}
	lim := escritura.Limits{Files: 10, Bytes: 1 << 20, FileBytes: 1 << 20}
	r, err := Compile(context.Background(), Options{Find: "viejo", With: "nuevo"})
	if err != nil {
		t.Fatal(err)
	}
	files := []codesearch.File{{Path: "bien.txt"}, {Path: "foto.png"}, {Path: "latin1.txt"}}
	plan, err := Build(context.Background(), src, "p", 1, files, r, lim)
	if err != nil {
		t.Fatal(err)
	}
	indexed := Plan{Tx: 1}
	if err := indexed.sortBinary(context.Background(), src, "p", files[1:], lim); err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 1 || plan.Files[0].Path != "bien.txt" {
		t.Fatalf("cambia: %+v", plan.Files)
	}
	for name, p := range map[string]Plan{"leyendo": plan, "con índice": indexed} {
		if p.Binary != 1 || len(p.Skipped) != 1 || p.Skipped[0] != (Skip{"latin1.txt", notUTF8}) {
			t.Errorf("%s: %d binarios, %+v", name, p.Binary, p.Skipped)
		}
	}
	if note := SkippedNote(plan.Skipped, 2); !strings.HasPrefix(note, "Sin cambiar, 3: latin1.txt (No está en UTF-8") || !strings.HasSuffix(note, "; y 2 más.") {
		t.Errorf("nota: %q", note)
	}
}

package reemplazo

import (
	"context"
	"fmt"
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

// El texto en latin1 no se cambia, pero se nombra; los binarios solo se cuentan.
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
	if len(plan.Files) != 1 || plan.Files[0].Path != "bien.txt" {
		t.Fatalf("cambia: %+v", plan.Files)
	}
	if plan.Binary != 1 || len(plan.Skipped) != 1 || plan.Skipped[0] != (Skip{"latin1.txt", notUTF8}) {
		t.Errorf("%d binarios, %+v", plan.Binary, plan.Skipped)
	}
	if note := SkippedNote(plan.Skipped, 2); !strings.HasPrefix(note, "Sin cambiar, 3: latin1.txt (No está en UTF-8") || !strings.HasSuffix(note, "; y 2 más.") {
		t.Errorf("nota: %q", note)
	}
}

// Más binarios que el tope de lecturas no dejan el plan incompleto.
func TestLosBinariosNoGastanElTope(t *testing.T) {
	src := mapSource{"z.txt": "viejo\n"}
	var files []codesearch.File
	for i := range maxReads + 1 {
		name := fmt.Sprintf("b%05d.bin", i)
		src[name] = "\x00viejo"
		files = append(files, codesearch.File{Path: name})
	}
	files = append(files, codesearch.File{Path: "z.txt"})
	r, err := Compile(context.Background(), Options{Find: "viejo", With: "nuevo"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Build(context.Background(), src, "p", 1, files, r, escritura.Limits{Files: 10, Bytes: 1 << 20, FileBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Incomplete != "" || plan.Binary != maxReads+1 || len(plan.Files) != 1 {
		t.Fatalf("incompleto %q, %d binarios, cambian %d", plan.Incomplete, plan.Binary, len(plan.Files))
	}
}

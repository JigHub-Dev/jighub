package debilitadas

import (
	"context"
	"testing"

	"jighub/internal/jigd"
)

type jigDePrueba struct {
	archivos  []jigd.FileDiff
	contenido map[string]string // «@N ruta»
	leidos    int
}

func (j *jigDePrueba) DiffRange(context.Context, string, uint64, uint64, string, bool) (jigd.Diff, error) {
	return jigd.Diff{Files: j.archivos}, nil
}

func (j *jigDePrueba) ReadFile(_ context.Context, _ string, tx uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	j.leidos++
	s, ok := j.contenido[string(rune('0'+tx))+" "+path]
	if !ok {
		return nil, jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
	}
	return []byte(s), jigd.CatInfo{}, nil
}

func TestDeCambio(t *testing.T) {
	ctx := context.Background()
	j := &jigDePrueba{archivos: []jigd.FileDiff{{Path: "b_test.go", OldPath: "x_test.go", Op: "rename"}},
		contenido: map[string]string{"4 x_test.go": goAntes, "5 b_test.go": "package x\n"}}
	res, err := DeCambio(ctx, j, "p", 5, nil)
	if err != nil || len(res.Avisos) != 2 || res.Avisos[0].Clase != Borrada || res.Avisos[0].Ruta != "b_test.go" {
		t.Fatalf("archivo renombrado y vaciado: %+v %v", res, err)
	}
	// Con un archivo que no se puede leer, nada se da por borrado.
	j.archivos = append(j.archivos, jigd.FileDiff{Path: "y_test.go", Op: "add"})
	if res, err := DeCambio(ctx, j, "p", 5, nil); err != nil || len(res.Avisos) != 0 {
		t.Fatalf("con un archivo sin leer: %+v %v", res, err)
	}
	j.leidos = 0
	if res, err := DeCambio(ctx, j, "p", 5, []string{"README.md", "main.go"}); err != nil || len(res.Avisos) != 0 || j.leidos != 0 {
		t.Fatalf("sin archivos de pruebas no se lee nada: %+v %v (%d lecturas)", res, err, j.leidos)
	}
}

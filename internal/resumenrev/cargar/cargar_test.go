package cargar

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/resumenrev"
)

// jigFalso tiene los archivos de cada @N.
type jigFalso struct {
	files map[uint64]map[string]string
	diff  jigd.Diff
}

func (j jigFalso) DiffStat(context.Context, string, uint64) (jigd.Diff, error) { return j.diff, nil }

func (j jigFalso) DiffRange(context.Context, string, uint64, uint64, string, bool) (jigd.Diff, error) {
	return j.diff, nil
}

func (j jigFalso) ReadFile(_ context.Context, _ string, tx uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	s, ok := j.files[tx][path]
	if !ok {
		return nil, jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
	}
	return []byte(s), jigd.CatInfo{Size: int64(len(s))}, nil
}

func (j jigFalso) ApprovalPolicy(context.Context, string) (jigd.ApprovalPolicy, error) {
	return jigd.ApprovalPolicy{Enabled: true, Zones: []jigd.Zone{{Name: "pagos"}}}, nil
}

func (j jigFalso) ZoneFor(_ context.Context, _, path string) (jigd.ZoneFor, error) {
	if path != "pago/viejo.go" {
		return jigd.ZoneFor{Path: path}, nil
	}
	return jigd.ZoneFor{Path: path, Held: true, Zones: []jigd.ZoneHit{{Zone: "pagos"}}}, nil
}

// Un renombre se compara con su ruta de antes, los responsables son los de antes del cambio y sacar un archivo de una zona
// protegida sigue contando.
func TestCambio(t *testing.T) {
	jd := jigFalso{
		files: map[uint64]map[string]string{
			4: {"pago/viejo.go": "package pago\n\nfunc F() {}\n", "CODEOWNERS": "* @ana\n"},
			5: {"otro/nuevo.go": "package otro\n\nfunc F() { _ = 1 }\n", "CODEOWNERS": "* @eva\n"},
		},
		diff: jigd.Diff{Files: []jigd.FileDiff{{Path: "otro/nuevo.go", OldPath: "pago/viejo.go", Op: "rename", Added: 1, Removed: 1}}},
	}
	got, err := Change(context.Background(), jd, "p", 5, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Change != 5 || len(got.Files) != 1 {
		t.Fatalf("resumen: %+v", got)
	}
	f := got.Files[0]
	if f.NotAnalyzed != "" || len(f.Definitions) != 1 || f.Definitions[0].What != resumenrev.DefChanged {
		t.Errorf("definiciones: %+v", f)
	}
	if !slices.Equal(f.Owners, []string{"ana"}) || !slices.Equal(f.Zones, []string{"pagos"}) {
		t.Errorf("responsables y zonas: %v %v", f.Owners, f.Zones)
	}
	other, err := Change(context.Background(), jd, "p", 5, false)
	if err != nil || other.ZonesUnknown == "" || len(other.Files[0].Zones) != 0 {
		t.Errorf("fuera de principal no se saben las zonas: %+v %v", other, err)
	}
}

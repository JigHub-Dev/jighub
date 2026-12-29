package migrate_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/migrate"
)

func TestBuildIndexLeeElEspejoDeMilEnMil(t *testing.T) {
	m := &fakeMirror{tip: 2500, shas: map[uint64]string{
		1:    "AAAA000000000000000000000000000000000001",
		1000: "bbbb000000000000000000000000000000001000",
		1001: "cccc000000000000000000000000000000001001",
		2500: "dddd000000000000000000000000000000002500",
	}}
	ix, err := migrate.BuildIndex(context.Background(), m, "app")
	if err != nil {
		t.Fatal(err)
	}
	// Antes de leer le pide al espejo que se ponga al día: un proyecto recién importado puede tenerlo atrasado.
	if len(m.ops) == 0 || m.ops[0] != "git_mirror" || m.args[0]["sync"] != true || m.args[0]["project"] != "app" {
		t.Errorf("primera llamada = %v %v", m.ops, m.args)
	}
	want := [][2]uint64{{1, 1000}, {1001, 2000}, {2001, 2500}}
	if len(m.ranges) != len(want) {
		t.Fatalf("tramos = %v, quería %v", m.ranges, want)
	}
	for i := range want {
		if m.ranges[i] != want[i] {
			t.Errorf("tramo %d = %v, quería %v", i, m.ranges[i], want[i])
		}
	}
	if ix.Tip() != 2500 || ix.Len() != 4 || ix.Missing != 2496 {
		t.Errorf("Tip=%d Len=%d Missing=%d", ix.Tip(), ix.Len(), ix.Missing)
	}
	// Mayúsculas y minúsculas valen igual, y los espacios de alrededor no cuentan.
	if got := ix.Find("aaaa000000000000000000000000000000000001").Tx; got != 1 {
		t.Errorf("SHA en minúsculas = %d", got)
	}
	if got := ix.Find("  BBBB000000000000000000000000000000001000\n").Tx; got != 1000 {
		t.Errorf("SHA en mayúsculas con espacios = %d", got)
	}
	if got := ix.Find("dddd000000000000000000000000000000002500").Tx; got != 2500 {
		t.Errorf("último @N = %d", got)
	}
	if got := ix.Find("eeee000000000000000000000000000000000000").Tx; got != 0 {
		t.Errorf("SHA desconocido debe dar 0, dio %d", got)
	}
	if got := ix.Find("").Tx; got != 0 {
		t.Errorf("SHA vacío debe dar 0, dio %d", got)
	}
}

func TestIndiceNuloOVacioNoEnlazaNada(t *testing.T) {
	var ix *migrate.CommitIndex
	if ix.Find(shaPull1).Tx != 0 {
		t.Error("un índice nulo no conoce ningún SHA")
	}
	e := migrate.NewIndex(7, map[string]uint64{strings.ToUpper(shaPull1): 5})
	if e.Find(shaPull1).Tx != 5 || e.Tip() != 7 || e.Len() != 1 {
		t.Errorf("NewIndex: Tx=%d Tip=%d Len=%d", e.Find(shaPull1).Tx, e.Tip(), e.Len())
	}
}

func TestBuildIndexSinCambiosEnElTronco(t *testing.T) {
	ix, err := migrate.BuildIndex(context.Background(), &fakeMirror{tip: 0}, "vacio")
	if err != nil || ix.Len() != 0 || ix.Tip() != 0 || ix.Missing != 0 {
		t.Fatalf("proyecto vacío: %+v, %v", ix, err)
	}
}

func TestNormalizeTag(t *testing.T) {
	cases := map[string]string{
		"v1.0.0":       "v1.0.0",
		"V1.0.0":       "v1.0.0",
		"V1.0-RC1":     "v1.0-rc1",
		"2024.1":       "v2024.1", // jig pide empezar por una letra
		"  1.2 ":       "v1.2",
		"release/1.0":  "release-1.0",
		"añejo":        "a-ejo",
		"-raro":        "v-raro",
		"":             "",
		"   ":          "",
		"mi_version-2": "mi_version-2",
	}
	for in, want := range cases {
		if got := migrate.NormalizeTag(in); got != want {
			t.Errorf("NormalizeTag(%q) = %q, quería %q", in, got, want)
		}
	}
	long := migrate.NormalizeTag("v" + strings.Repeat("9", 100))
	if len(long) != 64 {
		t.Errorf("un nombre largo se corta a 64 caracteres, dio %d", len(long))
	}
}

func TestPiezasEnOrdenYValidas(t *testing.T) {
	if got := strings.Join(migrate.Pieces, ","); got != "labels,milestones,issues,releases,pulls,wiki,discussions" {
		t.Errorf("orden de piezas = %s", got)
	}
	for _, p := range migrate.Pieces {
		if !migrate.ValidPiece(p) || migrate.PieceTitle(p) == p {
			t.Errorf("la pieza %q debe ser válida y tener un nombre para la persona", p)
		}
	}
	if migrate.ValidPiece("paquetes") || migrate.ValidPiece("") {
		t.Error("«paquetes» y vacío no son piezas")
	}
}

// Un origen con SHA-256 da identificadores de 64 cifras: uno abreviado a 40 sigue siendo abreviado.
func TestFindAbreviaLosSHADe64(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	ix := migrate.NewIndex(1, map[string]uint64{sha: 1})
	for _, n := range []int{12, 40, 63, 64} {
		if got := ix.Find(sha[:n]).Tx; got != 1 {
			t.Errorf("%d cifras: @%d", n, got)
		}
	}
}

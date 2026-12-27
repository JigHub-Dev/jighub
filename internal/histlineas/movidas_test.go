package histlineas_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"jighub/internal/histlineas"
	"jighub/internal/jigd"
)

// movedRepo es un jig con diffs y autoría escritos a mano, por «@N ruta».
type movedRepo struct {
	diffs  map[uint64][]jigd.FileDiff
	blames map[string][]jigd.BlameRange
}

func (m movedRepo) DiffPath(_ context.Context, _ string, tx any, path string) (jigd.Diff, error) {
	for _, f := range m.diffs[tx.(uint64)] {
		if f.Path == path {
			return jigd.Diff{Files: []jigd.FileDiff{f}}, nil
		}
	}
	return jigd.Diff{}, nil
}

func (m movedRepo) DiffStat(_ context.Context, _ string, tx uint64) (jigd.Diff, error) {
	return jigd.Diff{Files: m.diffs[tx]}, nil
}

func (m movedRepo) Blame(_ context.Context, _ string, path string, _ uint64) (jigd.BlameResult, error) {
	return jigd.BlameResult{Path: path, Ranges: m.blames[path]}, nil
}

const (
	movedA = "func sumaDeLosImportes(lista []int) (total int) {"
	movedB = "\tfor _, importe := range lista { total += importe }"
)

func TestLasLineasMovidasSonDeQuienLasEscribio(t *testing.T) {
	two := uint64(2)
	src := movedRepo{
		// @5 lleva el bloque de viejo.go a nuevo.go y añade una línea suya.
		diffs: map[uint64][]jigd.FileDiff{5: {
			{Path: "nuevo.go", Op: "add", Added: 4, Diff: "--- /dev/null\n+++ b/nuevo.go\n@@ -0,0 +1,4 @@\n+package suma\n+" + movedA + "\n+" + movedB + "\n+}\n"},
			{Path: "viejo.go", Op: "delete", Removed: 4, Diff: "--- a/viejo.go\n+++ /dev/null\n@@ -1,4 +0,0 @@\n-package viejo\n-" + movedA + "\n-" + movedB + "\n-}\n"},
		}},
		blames: map[string][]jigd.BlameRange{"viejo.go": {{From: 1, To: 4, Tx: &two, Agent: "ana"}}},
	}
	in := histlineas.MoveInput{Path: "nuevo.go", Lines: []string{"package suma", movedA, movedB, "}"}, LineTx: []uint64{5, 5, 5, 5}}
	res, err := histlineas.FollowMoves(context.Background(), src, "p", in)
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint64{5, 2, 2, 2}; !slices.Equal(res.LineTx, want) || !res.Any() {
		t.Fatalf("autoría: %v", res.LineTx)
	}
	if o := res.From[1]; o.By != 5 || o.Path != "viejo.go" || o.Line != 2 {
		t.Errorf("origen: %+v", o)
	}
	if res.From[0].By != 0 || res.Info[2].Agent != "ana" {
		t.Errorf("la línea nueva no se movió: %+v %+v", res.From[0], res.Info)
	}
}

func TestUnTramoCortoNoSeDaPorMovido(t *testing.T) {
	src := movedRepo{diffs: map[uint64][]jigd.FileDiff{3: {mod("--- a/a\n+++ b/a\n@@ -1,3 +1,3 @@\n-}\n x\n+}\n")}}}
	res, err := histlineas.FollowMoves(context.Background(), src, "p", histlineas.MoveInput{Path: "a", Lines: []string{"x", "}"}, LineTx: []uint64{1, 3}})
	if err != nil || res.Any() || !slices.Equal(res.LineTx, []uint64{1, 3}) {
		t.Fatalf("%v %v", res.LineTx, err)
	}
}

// Lo que devuelve una reversión es de quien lo había escrito antes de lo revertido, también una sola línea corta.
func TestLoQueDevuelveUnaReversionEsDeQuienLoTeniaAntes(t *testing.T) {
	two, three := uint64(2), uint64(3)
	src := movedRepo{
		// @4 cambió dos líneas de «a»; @5 lo revirtió.
		diffs: map[uint64][]jigd.FileDiff{4: {mod("--- a/a\n+++ b/a\n@@ -1,4 +1,4 @@\n uno\n-iva = 19\n+iva = 5\n tres\n-}\n+} // x\n")}},
		blames: map[string][]jigd.BlameRange{"a": {
			{From: 1, To: 1, Tx: &two, Agent: "ana"}, {From: 2, To: 2, Tx: &three, Agent: "leo"}, {From: 3, To: 4, Tx: &two, Agent: "ana"},
		}},
	}
	in := histlineas.MoveInput{Path: "a", Lines: []string{"uno", "iva = 19", "tres", "}"}, LineTx: []uint64{2, 5, 2, 5},
		Reverted: func(_ context.Context, tx uint64) (uint64, error) {
			if tx == 5 {
				return 4, nil
			}
			return 0, nil
		}}
	res, err := histlineas.FollowMoves(context.Background(), src, "p", in)
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint64{2, 3, 2, 2}; !slices.Equal(res.LineTx, want) {
		t.Fatalf("autoría: %v", res.LineTx)
	}
	if o := res.From[1]; o.By != 5 || o.Undid != 4 {
		t.Errorf("la línea no dice que volvió con la reversión: %+v", o)
	}
	if res.From[0].By != 0 {
		t.Errorf("lo que la reversión no tocó no lleva marca: %+v", res.From[0])
	}
}

// slowRepo no contesta hasta que se acaba el plazo.
type slowRepo struct{ movedRepo }

func (slowRepo) DiffStat(ctx context.Context, _ string, _ uint64) (jigd.Diff, error) {
	<-ctx.Done()
	return jigd.Diff{}, ctx.Err()
}

func TestLoCortadoPorElPlazoSeMarcaYDuraPoco(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in := histlineas.MoveInput{Path: "a", Lines: []string{movedA, movedB}, LineTx: []uint64{3, 3}}
		src := slowRepo{movedRepo{diffs: map[uint64][]jigd.FileDiff{3: {{Path: "a", Op: "add", Added: 2,
			Diff: "--- /dev/null\n+++ b/a\n@@ -0,0 +1,2 @@\n+" + movedA + "\n+" + movedB + "\n"}}}}}
		res, err := histlineas.FollowMoves(context.Background(), src, "p", in)
		if err != nil || !res.Cut || res.Lasts() <= 0 {
			t.Fatalf("cortado sin marcar: %+v %v", res, err)
		}
	})
}

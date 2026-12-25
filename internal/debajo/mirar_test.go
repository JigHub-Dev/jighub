package debajo

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// touches es un índice en memoria con la regla de la consulta TouchesSince.
type touches []store.TouchesSinceRow

func (all touches) TouchesSince(_ context.Context, q store.TouchesSinceParams) ([]store.TouchesSinceRow, error) {
	var out []store.TouchesSinceRow
	for _, r := range all {
		if r.Tx > q.Since && r.Tx <= q.Upto && watched(r.Path, q.Files, q.Prefixes) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b store.TouchesSinceRow) int {
		return cmp.Or(cmp.Compare(a.Tx, b.Tx), cmp.Compare(a.Path, b.Path))
	})
	return out[:min(len(out), int(q.Lim))], nil
}

func (touches) CutPathTouchTxs(context.Context, uuid.UUID) ([]int64, error) { return nil, nil }

func (touches) ListTrunkByTxs(_ context.Context, q store.ListTrunkByTxsParams) ([]store.TrunkIndex, error) {
	var out []store.TrunkIndex
	for _, tx := range q.Column2 {
		out = append(out, store.TrunkIndex{Tx: tx, Kind: "land"})
	}
	return out, nil
}

// Quien sigue Next llega a la punta aunque un cambio solo toque más archivos de los que se leen de una vez, y no pierde las
// líneas vigiladas de un archivo que quedó fuera de lo leído.
func TestUnCambioQueNoCabeNoDetieneAQuienSigue(t *testing.T) {
	index := touches{{Tx: 2, Path: "a.go", Op: "modify"}, {Tx: 4, Path: "a.go", Op: "modify"}}
	for i := range maxTouches + 500 {
		index = append(index, store.TouchesSinceRow{Tx: 3, Path: fmt.Sprintf("m/%05d", i), Op: "modify"})
	}
	index = append(index, store.TouchesSinceRow{Tx: 3, Path: "z.go", Op: "modify"})
	l := Looker{Index: index, Diff: func(_ context.Context, _ uint64, path string) (jigd.Diff, error) {
		return jigd.Diff{Files: []jigd.FileDiff{{Path: path, Op: "modify", Added: 2, Diff: "@@ -0,0 +1,2 @@\n+x\n+y\n"}}}, nil
	}}
	var seen []uint64
	lines := "10-12"
	for since, asks := uint64(1), 0; since < 4; asks++ {
		if asks > 4 {
			t.Fatalf("no avanza de @%d", since)
		}
		u := NewWatch(since)
		clean := func(s string) (string, bool) { return s, true }
		if !u.AddSpec("", clean) || !u.AddSpec("z.go:"+lines, clean) {
			t.Fatal("la vigilancia no vale")
		}
		out, err := l.Look(context.Background(), 4, u)
		if err != nil {
			t.Fatal(err)
		}
		if out.Next <= since {
			t.Fatalf("desde @%d sigue en @%d", since, out.Next)
		}
		for _, c := range out.Changes {
			seen = append(seen, c.Tx)
		}
		since, lines = out.Next, out.LinesNow["z.go"]
	}
	if !slices.Equal(seen, []uint64{2, 3, 4}) || lines != "12-14" {
		t.Errorf("cambios %v, líneas %q", seen, lines)
	}
}

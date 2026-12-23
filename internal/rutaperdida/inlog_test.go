package rutaperdida

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/jigd"
)

// En otro tronco no hay índice: se dice lo mismo leyendo el `log` de jig y sus diffs.
func TestQueFueDeLaRutaEnOtroTronco(t *testing.T) {
	// Por ruta, los @N que la tocaron, del más viejo al más nuevo.
	touched := map[string][]uint64{"a.go": {1, 3}, "b.go": {3, 4}, "c.go": {4}, "nueva.go": {6, 7}}
	diffs := map[uint64][]jigd.FileDiff{
		3: {{Op: "rename", OldPath: "a.go", Path: "b.go"}},
		4: {{Op: "rename", OldPath: "b.go", Path: "c.go"}},
	}
	src := Source{
		Log: func(_ context.Context, q jigd.LogQuery) (jigd.LogPage, error) {
			since, _ := strconv.ParseUint(strings.TrimPrefix(q.Since, "@"), 10, 64)
			var out jigd.LogPage
			for _, n := range slices.Backward(touched[q.Path]) {
				if (q.To == 0 || n <= q.To) && n > since && len(out.Records) < q.Limit {
					out.Records = append(out.Records, jigd.Record{Tx: n})
				}
			}
			return out, nil
		},
		Diff: func(_ context.Context, tx uint64) (jigd.Diff, error) { return jigd.Diff{Files: diffs[tx]}, nil },
	}
	find := func(ruta string, tx uint64) Found { return Find(context.Background(), src, uuid.Nil, ruta, tx) }

	if f := find("a.go", 5); f.RemovedIn != 3 || f.MovedTo != "c.go" {
		t.Fatalf("movido dos veces: %+v", f)
	}
	if f := find("nueva.go", 5); f.AddedIn != 6 || f.RemovedIn != 0 {
		t.Fatalf("creada después: %+v", f)
	}
	if f := find("nada.go", 5); !f.Empty() {
		t.Fatalf("sin historia: %+v", f)
	}
}

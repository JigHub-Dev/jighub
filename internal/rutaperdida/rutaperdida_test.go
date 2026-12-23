package rutaperdida

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// touches es un índice de juguete: por ruta, sus cambios del más viejo al más nuevo.
type touches map[string][]store.LatestTouchRow

func (t touches) LatestTouch(_ context.Context, a store.LatestTouchParams) (store.LatestTouchRow, error) {
	var last store.LatestTouchRow
	for _, r := range t[a.Path] {
		if r.Tx <= a.Tx {
			last = r
		}
	}
	if last.Tx == 0 {
		return last, pgx.ErrNoRows
	}
	return last, nil
}

func (t touches) FileHistory(_ context.Context, a store.FileHistoryParams) ([]store.FileHistoryRow, error) {
	var out []store.FileHistoryRow
	for _, r := range slices.Backward(t[a.Path]) {
		if r.Tx <= a.Tx {
			out = append(out, store.FileHistoryRow{Tx: r.Tx, Op: r.Op})
		}
	}
	return out, nil
}

func (t touches) PathsByNamePrefix(_ context.Context, a store.PathsByNamePrefixParams) ([]string, error) {
	var out []string
	for p, rows := range t {
		base := strings.ToLower(p[strings.LastIndex(p, "/")+1:])
		if strings.HasPrefix(base, a.Low) && rows[len(rows)-1].Op != "delete" {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out, nil
}

func row(tx int64, op string) store.LatestTouchRow { return store.LatestTouchRow{Tx: tx, Op: op} }

func TestQueFueDeLaRuta(t *testing.T) {
	idx := touches{
		"a.go":           {row(1, "add"), row(3, "delete")},
		"pkg/a.go":       {row(3, "add"), row(5, "delete")},
		"lib/a.go":       {row(5, "add")},
		"viejo.txt":      {row(1, "add"), row(2, "delete")},
		"nuevo.md":       {row(4, "add")},
		"web/README.md":  {row(1, "add")},
		"web/readme.txt": {row(1, "add")},
	}
	moves := map[uint64]jigd.Diff{
		3: {Files: []jigd.FileDiff{{Op: "rename", OldPath: "a.go", Path: "pkg/a.go"}}},
		5: {Files: []jigd.FileDiff{{Op: "rename", OldPath: "pkg/a.go", Path: "lib/a.go"}}},
	}
	src := Source{Q: idx, Diff: func(_ context.Context, tx uint64) (jigd.Diff, error) { return moves[tx], nil }}
	find := func(path string, tx uint64) Found { return Find(context.Background(), src, uuid.Nil, path, tx) }

	if f := find("a.go", 6); f.RemovedIn != 3 || f.MovedTo != "lib/a.go" || f.Explain() != `@3 lo movió: ahora está en "lib/a.go".` {
		t.Errorf("dos movimientos: %+v %q", f, f.Explain())
	}
	if f := find("viejo.txt", 6); f.RemovedIn != 2 || f.MovedTo != "" || f.Explain() != "@2 lo borró; la última versión está en @1." {
		t.Errorf("borrado: %+v %q", f, f.Explain())
	}
	if f := find("nuevo.md", 2); f.AddedIn != 4 || f.Explain() != "Se creó después, en @4." {
		t.Errorf("creado después: %+v %q", f, f.Explain())
	}
	if f := find("docs/Readme.md", 6); f.Empty() || !slices.Equal(f.Similar, []string{"web/README.md", "web/readme.txt"}) {
		t.Errorf("parecidos: %+v", f)
	}
	if f := find("nada.rs", 6); !f.Empty() || f.Explain() != "" {
		t.Errorf("sin nada: %+v", f)
	}
}

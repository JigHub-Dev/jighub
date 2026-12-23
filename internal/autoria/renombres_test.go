package autoria_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

type toques map[string][]store.FileHistoryRow

func (t toques) FileHistory(_ context.Context, a store.FileHistoryParams) ([]store.FileHistoryRow, error) {
	var out []store.FileHistoryRow
	for _, r := range t[a.Path] {
		if r.Tx <= a.Tx {
			out = append(out, r)
		}
	}
	return out, nil
}

func TestNombresDeAntes(t *testing.T) {
	idx := toques{
		"c.go": {{Tx: 9, Op: "modify"}, {Tx: 7, Op: "add"}},
		"b.go": {{Tx: 4, Op: "add"}},
		"a.go": {{Tx: 1, Op: "add"}},
	}
	from := map[string]string{"c.go": "b.go", "b.go": "a.go"}
	got, err := autoria.FormerNames(context.Background(), idx, uuid.Nil, "c.go", 10, func(_ context.Context, _ uint64, path string) (jigd.Diff, error) {
		f := jigd.FileDiff{Path: path, Op: "add"}
		if old := from[path]; old != "" {
			f.Op, f.OldPath = "rename", old
		}
		return jigd.Diff{Files: []jigd.FileDiff{f}}, nil
	})
	if err != nil || len(got) != 2 || got[0] != (autoria.Rename{Tx: 7, From: "b.go", To: "c.go"}) || got[1].From != "a.go" {
		t.Fatalf("%v %v", got, err)
	}
}

package issues_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

func TestSubIssueTreeAndOrder(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, 5)
	for _, c := range [][2]int{{2, 1}, {3, 1}, {4, 1}, {5, 3}} {
		if err := e.svc.SetParent(ctx, e.cp, c[0], ana, c[1]); err != nil {
			t.Fatalf("SetParent(%v): %v", c, err)
		}
	}
	direct := func() []int {
		t.Helper()
		tree, err := e.svc.Tree(ctx, e.cp, 1)
		if err != nil {
			t.Fatal(err)
		}
		if tree.Total != 4 || tree.More {
			t.Fatalf("árbol: %+v", tree)
		}
		var out []int
		for _, n := range tree.Nodes {
			out = append(out, n.Number)
		}
		return out
	}
	if got := direct(); !slices.Equal(got, []int{2, 3, 4}) {
		t.Fatalf("orden de partida: %v", got)
	}
	if err := e.svc.OrderChildren(ctx, e.cp, 1, []int{4, 2}); err != nil {
		t.Fatal(err)
	}
	if got := direct(); !slices.Equal(got, []int{4, 2, 3}) {
		t.Fatalf("ordenado: %v", got)
	}
	if err := e.svc.MoveChild(ctx, e.cp, 1, 3, -1); err != nil {
		t.Fatal(err)
	}
	if got := direct(); !slices.Equal(got, []int{4, 3, 2}) {
		t.Fatalf("subido: %v", got)
	}
	if err := e.svc.OrderChildren(ctx, e.cp, 1, []int{5}); !errors.Is(err, issues.ErrOrder) {
		t.Fatalf("un nieto no se ordena desde aquí: %v", err)
	}
}

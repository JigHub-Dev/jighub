package issues

import (
	"errors"
	"slices"
	"testing"
)

func TestBuildTreeCountsEveryLevel(t *testing.T) {
	node := func(n, parent int, state string) Node { return Node{Ref: Ref{Number: n, State: state}, Parent: parent} }
	// #1 → #3, #2; #2 → #4; #4 → #5. #9 cuelga de un padre que no llegó.
	got := buildTree(1, []Node{node(3, 1, "closed"), node(2, 1, "open"), node(4, 2, "closed"), node(5, 4, "open"), node(9, 8, "open")})
	if got.Total != 4 || got.Closed != 2 || !got.Deep() {
		t.Fatalf("árbol: total %d, cerrados %d", got.Total, got.Closed)
	}
	if two := got.Nodes[1]; two.Number != 2 || two.Total != 2 || two.Closed != 1 || two.Percent() != 50 {
		t.Fatalf("rama #2: %+v", two)
	}
	var flat []int
	for _, n := range got.Flat() {
		flat = append(flat, n.Number)
	}
	if !slices.Equal(flat, []int{3, 2, 4, 5}) {
		t.Fatalf("preorden: %v", flat)
	}
}

func TestReorderAndShift(t *testing.T) {
	cur := []int{2, 3, 4}
	for _, c := range []struct {
		got  func() ([]int, error)
		want []int
	}{
		{func() ([]int, error) { return reorder(cur, []int{4}) }, []int{4, 2, 3}},
		{func() ([]int, error) { return reorder(cur, []int{3, 2}) }, []int{3, 2, 4}},
		{func() ([]int, error) { return shift(cur, 3, -1) }, []int{3, 2, 4}},
		{func() ([]int, error) { return shift(cur, 2, -1) }, []int{2, 3, 4}},
		{func() ([]int, error) { return shift(cur, 2, 1) }, []int{3, 2, 4}},
		{func() ([]int, error) { return shift(cur, 4, 9) }, []int{2, 3, 4}},
	} {
		if got, err := c.got(); err != nil || !slices.Equal(got, c.want) {
			t.Fatalf("got %v (%v), quiero %v", got, err, c.want)
		}
	}
	for _, bad := range [][]int{{5}, {2, 2}} {
		if _, err := reorder(cur, bad); !errors.Is(err, ErrOrder) {
			t.Fatalf("reorder(%v): %v", bad, err)
		}
	}
	if _, err := shift(cur, 7, 1); !errors.Is(err, ErrOrder) {
		t.Fatalf("shift de otro: %v", err)
	}
}

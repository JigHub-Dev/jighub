package udiff

import (
	"context"
	"slices"
	"testing"
)

func TestSeguirLineas(t *testing.T) {
	at, ok := KeptLines(context.Background(), "a\nb\nc\nd", "cero\na\nb\nC\nd\n")
	if !ok || !slices.Equal(at, []int32{2, 3, 0, 5}) {
		t.Fatalf("at = %v %v", at, ok)
	}
	for _, c := range []struct {
		line, end, wantLine, wantEnd int
		ok                           bool
	}{
		{1, 2, 2, 3, true}, {4, 4, 5, 5, true}, {4, 0, 5, 0, true},
		{3, 3, 0, 0, false}, {2, 4, 0, 0, false}, {0, 0, 0, 0, false}, {5, 5, 0, 0, false},
	} {
		line, end, ok := Moved(at, c.line, c.end)
		if line != c.wantLine || end != c.wantEnd || ok != c.ok {
			t.Errorf("Moved(%d, %d) = %d, %d, %v", c.line, c.end, line, end, ok)
		}
	}
	if _, _, ok := Moved(nil, 1, 1); ok {
		t.Error("sin comparación no se mueve nada")
	}
}

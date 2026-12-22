package udiff

import (
	"context"
	"testing"
)

func TestMerge3(t *testing.T) {
	base := "1\n2\n3\n4\n5\n"
	for _, c := range []struct {
		name, mine, theirs, want string
		ok                       bool
	}{
		{"cada lado en su tramo", "uno\n2\n3\n4\n5\n", "1\n2\n3\n4\ncinco\n", "uno\n2\n3\n4\ncinco\n", true},
		{"mi lado ya lo tiene y siguió", "uno\n2\n3\n4\ncinco\n", "uno\n2\n3\n4\n5\n", "uno\n2\n3\n4\ncinco\n", true},
		{"solo ellos", base, "1\n2\nnuevo\n3\n4\n5\n", "1\n2\nnuevo\n3\n4\n5\n", true},
		{"los dos la misma línea", "1\n2\na\n4\n5\n", "1\n2\nb\n4\n5\n", "", false},
		{"añaden distinto al final", base + "a\n", base + "b\n", "", false},
		{"sin salto final", "uno\n2\n3\n4\n5", base, "uno\n2\n3\n4\n5", true},
		{"ellos borran, yo toco otra", "1\n2\n3\n4\ncinco\n", "2\n3\n4\n5\n", "2\n3\n4\ncinco\n", true},
	} {
		got, ok := Merge3(context.Background(), base, c.mine, c.theirs)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: %q %v; quería %q %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

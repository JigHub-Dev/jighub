package releases

import (
	"testing"

	"jighub/internal/jigd"
)

func TestDeshechos(t *testing.T) {
	// @2 lo deshace @3 (y lo recupera @4, que deshace @3); @5 lo deshace @6.
	u := newUndoing(map[int64]int64{3: 2, 4: 3, 6: 5})
	for tx, want := range map[int64]int64{2: 0, 3: 4, 4: 0, 5: 6, 7: 0} {
		if by, dead := u.deadBy(tx); by != want || dead != (want != 0) {
			t.Errorf("@%d: %d %v", tx, by, dead)
		}
	}
	file := func(path, diff string) jigd.Diff {
		return jigd.Diff{Files: []jigd.FileDiff{{Path: path, Diff: diff, Added: 1, Removed: 1}}}
	}
	did := file("a.go", "@@ -1 +1 @@\n-uno\n+dos\n")
	for name, c := range map[string]struct {
		undo jigd.Diff
		want bool
	}{
		"lo contrario":                  {file("a.go", "@@ -4 +4 @@\n-dos\n+uno\n"), true},
		"las mismas cuentas, otra cosa": {file("a.go", "@@ -1 +1 @@\n-dos\n+tres\n"), false},
		"otro archivo":                  {file("b.go", "@@ -1 +1 @@\n-dos\n+uno\n"), false},
		"sin texto":                     {file("a.go", ""), false},
	} {
		if got := inverse(did, c.undo); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

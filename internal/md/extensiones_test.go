package md

import "testing"

func TestIsFile(t *testing.T) {
	for name, want := range map[string]bool{"README.md": true, "a/b.MDX": true, "x.mkd": true, "n.Rmd": true, "a.txt": false, "md": false, "a.cmd": false} {
		if IsFile(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}

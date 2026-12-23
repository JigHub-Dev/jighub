package codeowners

import "testing"

func TestNonASCIIPaths(t *testing.T) {
	f := Parse("/diseño/ @ana\n*.año @bea\ndocs/\\é*.md @eva\n")
	for path, want := range map[string]string{"diseño/a.go": "ana", "x/y.año": "bea", "docs/é1.md": "eva"} {
		if owners, _, _ := f.Owners(path); len(owners) != 1 || owners[0] != want {
			t.Errorf("%q: %v, esperaba %q", path, owners, want)
		}
	}
}

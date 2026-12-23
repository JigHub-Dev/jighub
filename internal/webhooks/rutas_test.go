package webhooks

import (
	"slices"
	"testing"
)

func TestFiltroDeRutasDeUnWebhook(t *testing.T) {
	got, err := CleanPaths([]string{" src/ ", "", "docs/**/*.md", "src/"})
	if err != nil || !slices.Equal(got, []string{"src/**", "docs/**/*.md"}) {
		t.Fatalf("CleanPaths = %q, %v", got, err)
	}
	for _, bad := range [][]string{{"/src"}, {"a//b"}, {"a**"}, {"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"}} {
		if _, err := CleanPaths(bad); err != ErrPaths {
			t.Errorf("CleanPaths(%q) = %v, se esperaba ErrPaths", bad, err)
		}
	}
	for _, c := range []struct {
		changed []string
		want    bool
	}{
		{[]string{"README.md", "src/a/b.go"}, true},
		{[]string{"docs/x.md"}, true},
		{[]string{"SRC/A.go"}, true},
		{[]string{"README.md", "docs/x.txt"}, false},
		{nil, true}, // sin saber qué cambió, se avisa
	} {
		if PathsMatch(got, c.changed) != c.want {
			t.Errorf("PathsMatch(%q) = %v", c.changed, !c.want)
		}
	}
	if !PathsMatch(nil, []string{"x"}) {
		t.Error("sin filtro llega todo")
	}
}

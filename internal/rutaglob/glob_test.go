package rutaglob

import (
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"a/**", "a/b/c", true}, {"**/x", "x", true}, {"**/x", "a/b/x", true}, {"a/*/c", "a/b/c", true}, {"a/*", "a/b/c", false},
		{"a/**/c", "a/c", true}, {"*.go", "x.go", true}, {"*.go", "a/x.go", false}, {"x.??", "x.go", true}, {"A", "a", false},
		{"**", "a/b", true}, {"a*b*c", "aXbYc", true}, {"a*b*c", "aXbY", false},
	} {
		if Match(strings.Split(c.pattern, "/"), strings.Split(c.path, "/")) != c.want {
			t.Errorf("%q contra %q: %v", c.pattern, c.path, !c.want)
		}
	}
}

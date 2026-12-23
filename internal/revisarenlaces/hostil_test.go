package revisarenlaces

import (
	"context"
	"testing"
)

func FuzzCheck(f *testing.F) {
	f.Add("[a](b.md#c) [d](../../e) ![f](g) [h](#i)\n# J\n", "[k](%zz) [l](/m) <a id=n>")
	f.Add("[[x]] [y]: z\n<img src='w'>", "](](")
	f.Fuzz(func(t *testing.T, a, b string) {
		docs := map[string]string{"a.md": a, "d/b.md": b}
		Check(context.Background(), []string{"a.md", "d/b.md", "d/c"}, func(p string, max int) ([]byte, bool, bool) {
			s, ok := docs[p]
			return []byte(s[:min(len(s), max)]), len(s) <= max, ok
		})
	})
}

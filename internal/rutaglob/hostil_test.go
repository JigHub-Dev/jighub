package rutaglob

import (
	"strings"
	"testing"
)

func FuzzMatch(f *testing.F) {
	f.Add("**/a*?/**", "x/ab/c")
	f.Add("**/**/**", "")
	f.Add(strings.Repeat("*a", 100), strings.Repeat("a", 200))
	f.Fuzz(func(t *testing.T, pattern, path string) {
		if len(pattern) > 1000 || len(path) > 4000 {
			return
		}
		Match(strings.Split(pattern, "/"), strings.Split(path, "/"))
	})
}

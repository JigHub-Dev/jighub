package codeowners

import (
	"strings"
	"testing"
)

// Una carpeta alcanza lo de dentro a cualquier profundidad, y una ruta muy honda no cuesta el cuadrado de su largo.
func TestDeepPaths(t *testing.T) {
	deep := strings.Repeat("a/", 20_000) + "f.go"
	f := Parse(strings.Repeat("**/a/b @x\n", maxRules-4) + "a @dir\ndocs/ @docs\n/src/* @src\n/lib/*/ @nadie\n")
	for path, want := range map[string]string{
		deep:           "dir",
		"docs":         "",
		"docs/x/y":     "docs",
		"x/docs/y":     "docs",
		"src/m.go":     "src",
		"src/sub/m.go": "",
		"lib/a1/m.go":  "",
		"a":            "dir",
		"x/a/b/c":      "dir",
	} {
		owners, _, _ := f.Owners(path)
		if got := strings.Join(owners, " "); got != want {
			t.Errorf("%.40q: %q, esperaba %q", path, got, want)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("*.go @a\n/docs/ @b\n**/x/** @c\n", "docs/x/y.go")
	f.Add("\\", "a")
	f.Add("a\\ b\\# @x # y\n/ @y\n// @z\n** @w\n", "a b#/\n")
	f.Add(strings.Repeat("?*", maxStars)+" @x\n", strings.Repeat("/", 100))
	f.Fuzz(func(t *testing.T, src, path string) {
		file := Parse(src)
		file.Owners(path)
		file.Cover([]string{path})
		file.Suggest([]string{path})
		if match, ok := Pattern(src); ok {
			match(path)
		}
		if len(file.Rules) > maxRules || len(file.Warnings) > maxWarnings {
			t.Fatalf("%d reglas y %d avisos", len(file.Rules), len(file.Warnings))
		}
	})
}

package symbols

import (
	"slices"
	"strings"
	"testing"
)

func TestImportKeys(t *testing.T) {
	for _, c := range []struct {
		lang, src string
		want      []string
	}{
		{Go, "package a\n\nimport (\n\t\"fmt\"\n\tx \"example.com/lib/rng\"\n)\n", []string{"@go:fmt", "@go:example.com/lib/rng", ImportsKnown}},
		{TypeScript, "import d from '@acme/ui/boton'\nexport * from \"react\"\nconst x = require('lodash/get')\nimport y from './local'\n",
			[]string{"@js:@acme/ui", "@js:lodash", "@js:react", ImportsKnown}},
		{Python, "import os, mylib.text as t\nfrom otra.cosa import x\nfrom . import y\n# import nada\n", []string{"@py:otra", "@py:os", "@py:mylib", ImportsKnown}},
		{Java, "import a.b.C;\n", nil},
		{Go, "package a\n\nimport (\n", nil},
	} {
		got := importKeys(c.lang, []byte(c.src))
		a, b := slices.Clone(got), slices.Clone(c.want)
		slices.Sort(a)
		slices.Sort(b)
		if !slices.Equal(a, b) {
			t.Errorf("%s: %v, quería %v", c.lang, got, c.want)
		}
	}
	// Con más paquetes que el tope no se afirma que estén todos.
	var src strings.Builder
	for i := range maxImportKeys + 10 {
		src.WriteString("import p" + strings.Repeat("a", i%40) + "_" + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + "\n")
	}
	if got := importKeys(Python, []byte(src.String())); slices.Contains(got, ImportsKnown) {
		t.Errorf("%d claves y marcado como completo", len(got))
	}
}

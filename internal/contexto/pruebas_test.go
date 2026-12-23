package contexto

import (
	"slices"
	"testing"
)

func repo(files map[string]string) ([]File, Reader) {
	var list []File
	for p, body := range files {
		list = append(list, File{Path: p, Size: int64(len(body))})
	}
	slices.SortFunc(list, func(a, b File) int {
		if a.Path < b.Path {
			return -1
		}
		return 1
	})
	return list, func(p string, max int) ([]byte, bool) {
		body, ok := files[p]
		if !ok {
			return nil, false
		}
		if len(body) > max {
			return []byte(body[:max]), false
		}
		return []byte(body), true
	}
}

func find(t Tests, path string) string {
	for _, x := range t.Tests {
		if x.Path == path {
			return x.Why
		}
	}
	return ""
}

func TestPruebasPorNombreCarpetaEImportacion(t *testing.T) {
	files, read := repo(map[string]string{
		"go.mod":               "module x\n",
		"pago/pago.go":         "package pago\n",
		"pago/pago_test.go":    "package pago\n",
		"pago/otro_test.go":    "package pago\n",
		"api/api_test.go":      "package api\n\nimport \"x/pago\"\n",
		"web/src/cart.ts":      "export const c = 1\n",
		"web/test/flow.ts":     "import {c} from '../src/cart'\n",
		"web/test/nada.ts":     "import x from 'react'\n",
		"web/src/cart.test.ts": "",
		"lib/solo.py":          "def f(): pass\n",
		"rust/src/a.rs":        "fn a() {}\n#[cfg(test)]\nmod t {}\n",
	})
	got := RelatedTests(files, []string{"pago/pago.go"}, read)
	if find(got, "pago/pago_test.go") != WhyName || find(got, "pago/otro_test.go") != WhyFolder || find(got, "api/api_test.go") != WhyImport {
		t.Fatalf("Go: %+v", got)
	}
	if got.Tests[0].Path != "pago/pago_test.go" || len(got.Untested) != 0 {
		t.Errorf("la del mismo nombre va primero: %+v", got)
	}
	got = RelatedTests(files, []string{"web/src/cart.ts"}, read)
	if find(got, "web/src/cart.test.ts") != WhyName || find(got, "web/test/flow.ts") != WhyImport {
		t.Errorf("TypeScript: %+v", got)
	}
	got = RelatedTests(files, []string{"lib/solo.py", "rust/src/a.rs"}, read)
	if !slices.Equal(got.Untested, []string{"lib/solo.py"}) || find(got, "rust/src/a.rs") != WhyInline {
		t.Errorf("sin pruebas y pruebas dentro: %+v", got)
	}
}

func TestExpandeCarpetas(t *testing.T) {
	files, _ := repo(map[string]string{"pago/a.go": "", "pago/a_test.go": "", "pago/leeme.md": ""})
	got, cut := Expand(files, []string{"pago", "no/existe.go", "pago/a.go"})
	if cut || !slices.Equal(got, []string{"pago/a.go", "no/existe.go"}) {
		t.Errorf("%v %v", got, cut)
	}
}

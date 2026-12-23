package codesearch

import "testing"

func TestPathFilterNonASCII(t *testing.T) {
	_, f := ParseQuery("ruta:Diseño/*.md archivo:año?.md x")
	if !f.PathFilter()("diseño/año1.md") {
		t.Error("un filtro con comodines no casa con una ruta que no es ASCII")
	}
}

func FuzzParseQuery(f *testing.F) {
	f.Add("ruta:src/**/*.go -archivo:*_test.go lenguaje:go \"a b\" x", "src/a/b.go")
	f.Add("ruta:\" agente:á contiene:\xff -ruta:**/", "á/\xff")
	f.Add("ruta:**********", "")
	f.Fuzz(func(t *testing.T, q, path string) {
		if len(q) > 2*MaxPattern || len(path) > 1024 {
			return // lo que dejan pasar quienes buscan
		}
		pat, filt := ParseQuery(q)
		Unquote(pat)
		filt.PathFilter()(path)
		if filt.count() > maxFilters {
			t.Fatalf("%d filtros", filt.count())
		}
	})
}

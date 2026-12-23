package web

import (
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"reflect"
	"testing"
)

func TestSplitRef(t *testing.T) {
	cases := []struct {
		in     string
		tx     uint64
		hasRef bool
		rest   string
		ok     bool
	}{
		{"src/a.go", 0, false, "src/a.go", true},
		{"@35/src/a.go", 35, true, "src/a.go", true},
		{"@35", 35, true, "", true},
		{"/@7/x", 7, true, "x", true},
		{"@0/x", 0, false, "", false},
		{"@abc/x", 0, false, "", false},
		{"", 0, false, "", true},
	}
	for _, c := range cases {
		tx, has, rest, ok := splitRef(c.in)
		if tx != c.tx || has != c.hasRef || rest != c.rest || ok != c.ok {
			t.Errorf("splitRef(%q) = %d,%v,%q,%v", c.in, tx, has, rest, ok)
		}
	}
}

func TestCodeLinks(t *testing.T) {
	tip := vbase.CodeLinks{Base: "/e/p", Tx: 70, AtTip: true}
	old := vbase.CodeLinks{Base: "/e/p", Tx: 35}
	if got := tip.Tree(""); got != "/e/p/arbol/" {
		t.Errorf("raíz en la punta = %q", got)
	}
	if got := old.Tree(""); got != "/e/p/arbol/@35" {
		t.Errorf("raíz en @35 = %q", got)
	}
	if got := old.File("a b/c#d.go"); got != "/e/p/archivo/@35/a%20b/c%23d.go" {
		t.Errorf("archivo escapado = %q", got)
	}
	if got := tip.File("x.go"); got != "/e/p/archivo/x.go" {
		t.Errorf("archivo en la punta = %q", got)
	}
	if got := tip.PermaFile("x.go"); got != "/e/p/archivo/@70/x.go" {
		t.Errorf("permanente = %q", got)
	}
	if got := old.History("x.go"); got != "/e/p/historia/x.go?hasta=@35" {
		t.Errorf("historia = %q", got)
	}
}

func TestParseQuery(t *testing.T) {
	q := parseQuery(`blame ruta:src/web agente:ana etiqueta:"mi tarea" línea`)
	if q.Text != "blame línea" || !reflect.DeepEqual(q.Paths, []string{"src/web"}) || q.Agent != "ana" || q.Tag != "mi tarea" {
		t.Errorf("consulta mal separada: %+v", q)
	}
	q = parseQuery(`ruta:*.go ruta:internal`)
	if q.Text != "" || len(q.Paths) != 2 || !q.Filtered() {
		t.Errorf("filtros múltiples: %+v", q)
	}
	q = parseQuery(`http://x ruta:`)
	if q.Text != "http://x ruta:" || q.Filtered() {
		t.Errorf("sin valor no es filtro: %+v", q)
	}
}

func TestPathMatchAndFuzzy(t *testing.T) {
	if !pathMatch("*.go", "internal/web/code.go") || pathMatch("*.go", "web/a.js") {
		t.Error("comodín por nombre")
	}
	if !pathMatch("WEB/co", "internal/web/code.go") {
		t.Error("contiene sin mayúsculas")
	}
	exact := fuzzyScore([]string{"code.go"}, "internal/web/code.go")
	prefix := fuzzyScore([]string{"code"}, "internal/web/code_views.templ")
	inside := fuzzyScore([]string{"code"}, "internal/web/decode.go")
	inPath := fuzzyScore([]string{"code"}, "internal/codecs/x.go")
	if !(exact > prefix && prefix > inside && inside > inPath && inPath > 0) {
		t.Errorf("orden: exacto=%d prefijo=%d dentro del nombre=%d dentro de la ruta=%d", exact, prefix, inside, inPath)
	}
	if fuzzyScore([]string{"zzz"}, "internal/web/code.go") != 0 {
		t.Error("no debe coincidir")
	}
	if fuzzyScore([]string{"cde"}, "internal/web/code.go") == 0 {
		t.Error("subsecuencia del nombre debe coincidir")
	}
	if fuzzyScore([]string{"iwc"}, "internal/web/code.go") != 0 {
		t.Error("una subsecuencia repartida por la ruta no debe coincidir")
	}
}

func TestMarkSegments(t *testing.T) {
	got := vcodigo.MarkSegments("Func Foo() { foo }", []string{"foo"})
	want := []vcodigo.MarkSeg{{Text: "Func ", Hit: false}, {Text: "Foo", Hit: true}, {Text: "() { ", Hit: false}, {Text: "foo", Hit: true}, {Text: " }", Hit: false}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("segmentos = %+v", got)
	}
	if got := vcodigo.MarkSegments("sin nada", nil); len(got) != 1 || got[0].Hit {
		t.Errorf("sin términos = %+v", got)
	}
	// no parte caracteres de varios bytes
	for _, s := range vcodigo.MarkSegments("ñandú foo ñ", []string{"foo"}) {
		if s.Text == "" {
			t.Errorf("tramo vacío")
		}
	}
}

func TestParseRange(t *testing.T) {
	if tr, a, b, ok := parseRangeT("@35..@42"); !ok || tr != "" || a != 35 || b != 42 {
		t.Errorf("rango = %q %d %d %v", tr, a, b, ok)
	}
	if tr, a, b, ok := parseRangeT("0..7"); !ok || tr != "" || a != 0 || b != 7 {
		t.Errorf("rango sin @ = %q %d %d %v", tr, a, b, ok)
	}
	if _, _, _, ok := parseRangeT("@1..x"); ok {
		t.Error("rango inválido aceptado")
	}
}

func TestMaxCols(t *testing.T) {
	if got := maxCols([]byte("ab\n\tcdef\nñññ")); got != 8 {
		t.Errorf("maxCols = %d", got)
	}
}

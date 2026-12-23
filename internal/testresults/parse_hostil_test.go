package testresults

import (
	"strings"
	"testing"

	"jighub/internal/analysis"
)

// Lo invisible, lo que reordena el texto y los saltos no llegan a lo guardado: de ahí lo leen la web, la API, MCP y jh.
func TestParseNombresHostiles(t *testing.T) {
	got, err := Parse(strings.NewReader(`<testsuite name="s&#10;t"><testcase classname="c&#x200B;d" name="x&#x202E;&#x200B;&#x9B;&#10;y" file="javascript:alert(1)" line="3">`+
		`<failure message="m&#x202E;n">d&#x202E;e</failure></testcase></testsuite>`), "")
	if err != nil || len(got.Cases) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	c := got.Cases[0]
	for campo, x := range map[string]struct{ got, want string }{
		"suite": {c.Suite, "s t"}, "clase": {c.Class, "cd"}, "nombre": {c.Name, "x y"},
		"mensaje": {c.Message, "mn"}, "salida": {c.Detail, "de"}, "ruta": {c.Path, ""},
	} {
		if x.got != x.want {
			t.Errorf("%s: %q, se esperaba %q", campo, x.got, x.want)
		}
	}
}

func TestWhereRutasHostiles(t *testing.T) {
	for _, c := range []struct {
		file string
		line int
		path string
		want int
	}{
		{"javascript:alert(1)", 3, "", 0},
		{`a\b.go`, 3, "", 0},
		{"a/b\u202e.go", 3, "", 0},
		{"a/b.go\n", 3, "", 0},
		{"a/../../b.go", 3, "", 0},
		{"a/b.go", -5, "a/b.go", 0},
		{"a/b.go", analysis.MaxLine + 1, "a/b.go", 0},
	} {
		if p, l := Where(c.file, c.line, "", ""); p != c.path || l != c.want {
			t.Errorf("%q:%d: %q %d", c.file, c.line, p, l)
		}
	}
}

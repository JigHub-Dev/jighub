package codeowners

import (
	"reflect"
	"strings"
	"testing"
)

func TestOwners(t *testing.T) {
	src := `
# dueños generales
*                       @ana
*.go                    @robot-x @bea
/docs/                  @carla   # carpeta de la raíz
docs/*                  @doc-solo
internal/web/**         @web-team
**/gen/x.go             @gen
a/**/b.txt              @cadena
/README.md              @ana @bea
vendor/                 @vend
vendor/propio/          # sin dueño: se deshace lo anterior
\#raro                  @hash
`
	f := Parse(src)
	if len(f.Warnings) != 0 {
		t.Fatalf("avisos inesperados: %v", f.Warnings)
	}
	cases := []struct {
		path string
		want []string
		line int
	}{
		{"notas.txt", []string{"ana"}, 3},
		{"main.go", []string{"robot-x", "bea"}, 4},
		{"cmd/jighub/main.go", []string{"robot-x", "bea"}, 4},
		{"docs/guia.md", []string{"doc-solo"}, 6},      // docs/* pisa a /docs/ para sus archivos directos
		{"docs/uno/dos.md", []string{"carla"}, 5},      // pero no alcanza a las subcarpetas
		{"otro/docs/guia.md", []string{"ana"}, 3},      // /docs/ solo cuenta desde la raíz y docs/* también
		{"docs/x.go", []string{"doc-solo"}, 6},         // última coincidencia gana
		{"internal/web/a.go", []string{"web-team"}, 7}, // dir/** a cualquier profundidad
		{"internal/web/ui/b.templ", []string{"web-team"}, 7},
		{"internal/web", []string{"ana"}, 3}, // dir/** no alcanza a la carpeta misma
		{"x/y/gen/x.go", []string{"gen"}, 8},
		{"gen/x.go", []string{"gen"}, 8},
		{"a/b.txt", []string{"cadena"}, 9},
		{"a/1/2/b.txt", []string{"cadena"}, 9},
		{"README.md", []string{"ana", "bea"}, 10},
		{"sub/README.md", []string{"ana"}, 3}, // /README.md solo en la raíz
		{"vendor/lib/z.c", []string{"vend"}, 11},
		{"pkg/vendor/z.c", []string{"vend"}, 11},
		{"vendor/propio/q.c", nil, 12},
		{"#raro", []string{"hash"}, 13},
	}
	for _, c := range cases {
		got, line, ok := f.Owners(c.path)
		if (len(c.want) > 0) != ok {
			t.Errorf("%s: ok=%v, quería dueños %v", c.path, ok, c.want)
			continue
		}
		if !reflect.DeepEqual(got, c.want) && !(len(got) == 0 && len(c.want) == 0) {
			t.Errorf("%s: dueños %v, quería %v", c.path, got, c.want)
		}
		if line != c.line {
			t.Errorf("%s: regla de la línea %d, quería %d", c.path, line, c.line)
		}
	}
}

func TestNoRules(t *testing.T) {
	var nilFile *File
	if _, _, ok := nilFile.Owners("a"); ok {
		t.Fatal("un archivo ausente no da dueños")
	}
	f := Parse("# solo comentarios\n\n   \n")
	if _, _, ok := f.Owners("a.go"); ok || len(f.Rules) != 0 {
		t.Fatalf("sin reglas no hay dueños: %+v", f)
	}
}

func TestWarnings(t *testing.T) {
	f := Parse("*.go ana@correo.com @bea\n/x/ @@raro @\n")
	if len(f.Rules) != 2 {
		t.Fatalf("reglas: %+v", f.Rules)
	}
	if got := f.Rules[0].Owners; !reflect.DeepEqual(got, []string{"bea"}) {
		t.Fatalf("dueños de la 1: %v", got)
	}
	if len(f.Warnings) != 3 {
		t.Fatalf("avisos: %v", f.Warnings)
	}
	if !strings.Contains(f.Warnings[0], "línea 1") || !strings.Contains(f.Warnings[0], "ana@correo.com") {
		t.Fatalf("aviso: %q", f.Warnings[0])
	}
}

func TestTeamKeptAsWritten(t *testing.T) {
	f := Parse("/infra/ @acme/plataforma @ana\n")
	got, _, ok := f.Owners("infra/main.tf")
	if !ok || !reflect.DeepEqual(got, []string{"acme/plataforma", "ana"}) {
		t.Fatalf("%v %v", got, ok)
	}
}

func TestCaseAndSlashes(t *testing.T) {
	f := Parse("/src/*.rs @r\n")
	if _, _, ok := f.Owners("/src/lib.rs"); !ok {
		t.Error("una ruta con / inicial se normaliza")
	}
	if _, _, ok := f.Owners("src/a/lib.rs"); ok {
		t.Error("src/*.rs no entra en subcarpetas")
	}
	if _, _, ok := f.Owners("SRC/lib.rs"); ok {
		t.Error("las rutas distinguen mayúsculas, como en git")
	}
}

func TestSuggest(t *testing.T) {
	f := Parse("*.go @robot-x @Bea\n/docs/ @bea\n/sql/ @Ana\n/web/ # sin dueño\n")
	groups, unowned, _ := f.Suggest([]string{"a.go", "docs/x.md", "sql/q.sql", "web/i.js", "b.go", "README"})
	want := []Group{
		{Owner: "Ana", Paths: []string{"sql/q.sql"}},
		{Owner: "Bea", Paths: []string{"a.go", "b.go"}},
		{Owner: "robot-x", Paths: []string{"a.go", "b.go"}},
	}
	// «bea» de /docs/ y «Bea» de *.go son la misma persona: un solo grupo con las tres rutas, en el orden en que llegaron.
	want[1].Paths = []string{"a.go", "docs/x.md", "b.go"}
	if !reflect.DeepEqual(groups, want) {
		t.Fatalf("grupos:\n got %+v\nwant %+v", groups, want)
	}
	if !reflect.DeepEqual(unowned, []string{"web/i.js", "README"}) {
		t.Fatalf("sin dueño: %v", unowned)
	}
	if g, u, _ := (*File)(nil).Suggest([]string{"a"}); len(g) != 0 || len(u) != 1 {
		t.Fatalf("sin archivo: %v %v", g, u)
	}
}

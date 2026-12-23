package usos

import (
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/symbols"
)

func TestIncludeReaches(t *testing.T) {
	home := store.Project{ID: uuid.New()}
	user := store.Project{ID: uuid.New()}
	files := map[uuid.UUID]map[string][]string{
		home.ID: {
			"include/acme/str.h": nil,
			"include/acme/all.h": {"acme/str.h"},
			"include/acme/a.h":   {"acme/b.h"},
			"include/acme/b.h":   {"acme/a.h"}, // un ciclo
			"include/acme/yo.h":  {"acme/yo.h"},
			"include/todo.h":     {"acme/all.h"},
			"include/acme/h0.h":  {"acme/h1.h"},
			"include/acme/h1.h":  {"acme/h2.h"},
			"include/acme/h2.h":  {"acme/h3.h"},
			"include/acme/h3.h":  {"acme/h4.h"},
			"include/acme/h4.h":  {"acme/h5.h"},
			"include/acme/h5.h":  {"acme/str.h"},
		},
		user.ID: {"src/propio.h": {"acme/str.h"}, "src/otro.h": {"stdio_propio.h"}},
	}
	asked := 0
	open := func(p store.Project, _, spec string) header {
		asked++
		for f, inc := range files[p.ID] {
			if strings.HasSuffix("/"+f, "/"+spec) {
				return header{path: f, includes: inc}
			}
		}
		return header{}
	}
	o := &Origin{Name: "acme_trim", Family: famC, home: home, header: "include/acme/str.h", Exact: []string{"acme/str.h", "str.h"}}
	for _, c := range []struct {
		spec     string
		declared bool
		want     bool
	}{
		{"acme/all.h", false, true}, // la cabecera paraguas
		{"propio.h", false, true},   // una propia que incluye la de fuera
		{"todo.h", true, true},      // sin carpeta, con la dependencia declarada
		{"todo.h", false, false},    // sin carpeta y sin declarar no se busca fuera
		{"acme/a.h", false, false},  // el ciclo acaba
		{"acme/yo.h", false, false}, // incluirse a sí misma también
		{"acme/h0.h", false, false}, // más larga que el tope
		{"acme/h3.h", false, true},  // dentro del tope
		{"acme/no.h", true, false},
		{"otro.h", true, false},
	} {
		asked = 0
		if got := includeReaches(o, user, "src/a.c", c.spec, c.declared, open); got != c.want {
			t.Errorf("%s (declarada %v): %v", c.spec, c.declared, got)
		}
		if asked > 2*maxIncludeSteps {
			t.Errorf("%s: %d cabeceras pedidas", c.spec, asked)
		}
	}
	// Una cabecera con miles de inclusiones distintas no pasa de los topes.
	var many []string
	for i := range 10_000 {
		many = append(many, "acme/n"+strconv.Itoa(i)+".h")
	}
	files[home.ID]["include/acme/mil.h"] = many
	asked = 0
	if includeReaches(o, user, "src/a.c", "acme/mil.h", false, open) || asked > 2*maxIncludeSteps {
		t.Errorf("miles de inclusiones: %d cabeceras pedidas", asked)
	}
}

func TestIncludesOf(t *testing.T) {
	src := "#include <stdio.h>\n#include \"a.h\"\n// #include \"b.h\"\n/*\n#include \"c.h\"\n*/\nconst char *s = \"#include <d.h>\";\n#include <e/f.h>\n#include \"a.h\"\n"
	if got := strings.Join(includesOf("x.c", src), " "); got != "a.h e/f.h" {
		t.Errorf("inclusiones: %q", got)
	}
}

func TestCUsesThroughHeader(t *testing.T) {
	o := &Origin{Name: "acme_trim", Path: "include/acme/str.h", Family: famC, Kind: symbols.KindFunc, Exact: []string{"acme/str.h"}}
	var tried []string
	via := func(_, spec string, _ bool) bool { tried = append(tried, spec); return spec == "acme/all.h" }
	src := "#include <stdio.h>\n#include <acme/all.h>\nint x = acme_trim(0);\n"
	f, ok := cUsesVia(o, nil, "src/a.c", src, via)
	if !ok || f.Certainty != Maybe || len(tried) != 1 {
		t.Errorf("por una cabecera intermedia: %v %+v %v", ok, f, tried)
	}
	if _, ok := cUses(o, nil, "src/a.c", src); ok {
		t.Error("sin seguir inclusiones no es un uso")
	}
	// Sin nombrarlo no se sigue ninguna cabecera.
	tried = nil
	if _, ok := cUsesVia(o, nil, "src/a.c", "#include <acme/all.h>\n// acme_trim\n", via); ok || len(tried) != 0 {
		t.Errorf("solo en un comentario: %v %v", ok, tried)
	}
}

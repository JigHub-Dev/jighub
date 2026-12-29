package reemplazo_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/reemplazo"
	"jighub/internal/store"
)

// Un «\r» suelto corta la línea para el buscador y no para reemplazar: con preselección sale el mismo plan que leyéndolo todo.
func TestRetornoSueltoNoDejaArchivosFuera(t *testing.T) {
	files := map[string]string{
		"literal.txt": "uno\rviejo\rdos\n",
		"punto.txt":   "a\rb\n",
		"clase.txt":   "ini\rfin\n",
		"sinfijo.txt": "1\r2\n",
		"nada.txt":    "zzz\n",
	}
	run := func(o reemplazo.Options, broken bool) (reemplazo.Plan, int) {
		t.Helper()
		repo := fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Files: files}}}
		if broken { // sin buscador no hay preselección: se lee todo
			repo.Answer = func(op string, _ map[string]any) (any, *jigd.Error, bool) {
				return nil, &jigd.Error{Code: "Internal", Message: "roto"}, op == "code_search"
			}
		}
		fj := fakejigd.New(t, repo)
		plan, err := reemplazo.Run(context.Background(), reemplazo.Env{JD: fj.Client}, store.Project{ID: uuid.New(), JigdProject: "jig"}, 1, o,
			escritura.Limits{Files: 10, Bytes: 1 << 20, FileBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		return plan, fj.Calls("cat")
	}
	for _, c := range []struct {
		find, mode, changes string
		narrows             bool // hay texto obligado con que preseleccionar
	}{
		{"viejo", reemplazo.ModeLiteral, "literal.txt", true},
		{"a.b", reemplazo.ModeRegex, "punto.txt", true},
		{"ini[^x]+fin", reemplazo.ModeRegex, "clase.txt", true},
		{"[0-9][^a-z][0-9]", reemplazo.ModeRegex, "sinfijo.txt", false},
	} {
		o := reemplazo.Options{Find: c.find, With: "N", Mode: c.mode}
		got, reads := run(o, false)
		want, all := run(o, true)
		if len(want.Files) != 1 || want.Files[0].Path != c.changes {
			t.Fatalf("%q: leyéndolo todo cambia %+v", c.find, want.Files)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: con preselección %+v, leyéndolo todo %+v", c.find, got, want)
		}
		if c.narrows != (reads < all) {
			t.Errorf("%q: %d lecturas con preselección y %d sin ella", c.find, reads, all)
		}
	}
}

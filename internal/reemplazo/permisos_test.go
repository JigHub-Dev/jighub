package reemplazo_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/escritura"
	"jighub/internal/reemplazo"
)

// Topes de un lote aunque se repita con la misma clave: ni más proyectos ni más archivos, y lo ya propuesto no se vuelve a tocar.
func TestRunBatchTopes(t *testing.T) {
	old := uuid.New()
	full := make([]reemplazo.Item, reemplazo.MaxBatchProjects)
	for i := range full {
		full[i] = reemplazo.Item{Project: uuid.New(), State: reemplazo.StateFailed}
	}
	for _, c := range []struct {
		name    string
		before  []reemplazo.Item
		target  uuid.UUID
		room    int // 0: no se llama a apply
		state   string
		written int
	}{
		{"lote vacío", nil, uuid.New(), reemplazo.MaxBatchFiles, reemplazo.StateEmpty, 1},
		{"queda poco sitio", []reemplazo.Item{{Project: old, State: reemplazo.StateProposed, Files: reemplazo.MaxBatchFiles - 10}}, uuid.New(), 10, reemplazo.StateEmpty, 1},
		{"sin sitio", []reemplazo.Item{{Project: old, State: reemplazo.StateProposed, Files: reemplazo.MaxBatchFiles}}, uuid.New(), 0, reemplazo.StateFailed, 1},
		{"ya propuesto", []reemplazo.Item{{Project: old, State: reemplazo.StateProposed, Files: 1}}, old, 0, reemplazo.StateProposed, 0},
		{"un proyecto más de los que caben", full, uuid.New(), 0, reemplazo.StateFailed, 0},
		{"reintento dentro del lote lleno", full, full[0].Project, reemplazo.MaxBatchFiles, reemplazo.StateEmpty, 1},
	} {
		room, written := 0, 0
		out, err := reemplazo.RunBatch(context.Background(), []reemplazo.Target{{Project: c.target, BaseTx: 1}}, c.before,
			func(_ context.Context, _ reemplazo.Target, n int) (reemplazo.Item, bool) {
				room = n
				return reemplazo.Item{State: reemplazo.StateEmpty}, false
			},
			func(context.Context, reemplazo.Item) error { written++; return nil })
		if err != nil || len(out) != 1 || out[0].State != c.state || room != c.room || written != c.written {
			t.Errorf("%s: %v %+v sitio=%d anotadas=%d", c.name, err, out, room, written)
		}
	}
}

func TestBatchID(t *testing.T) {
	org, actor := uuid.New(), uuid.New()
	base := reemplazo.Options{Find: "a", With: "b"}
	id := reemplazo.BatchID(org, actor, "k", base)
	if reemplazo.BatchID(org, actor, "k", reemplazo.Options{Find: "a", With: "b", Paths: []string{}}) != id {
		t.Error("sin rutas y con la lista vacía es el mismo lote")
	}
	for name, other := range map[string]uuid.UUID{
		"otra cuenta":       reemplazo.BatchID(org, uuid.New(), "k", base),
		"otra clave":        reemplazo.BatchID(org, actor, "k2", base),
		"otro texto":        reemplazo.BatchID(org, actor, "k", reemplazo.Options{Find: "a", With: "c"}),
		"otro modo":         reemplazo.BatchID(org, actor, "k", reemplazo.Options{Find: "a", With: "b", Mode: reemplazo.ModeRegex}),
		"otras rutas":       reemplazo.BatchID(org, actor, "k", reemplazo.Options{Find: "a", With: "b", Paths: []string{"src/"}}),
		"otra organización": reemplazo.BatchID(uuid.New(), actor, "k", base),
	} {
		if other == id {
			t.Errorf("%s: mismo lote", name)
		}
	}
}

func TestClaim(t *testing.T) {
	id := uuid.New()
	release, ok := reemplazo.Claim(id)
	if !ok {
		t.Fatal("libre")
	}
	if _, ok := reemplazo.Claim(id); ok {
		t.Error("dos a la vez")
	}
	release()
	again, ok := reemplazo.Claim(id)
	if !ok {
		t.Fatal("al soltarlo vuelve a estar libre")
	}
	again()
}

func TestTopesDePatron(t *testing.T) {
	var bad *reemplazo.Invalid
	many := make([]string, escritura.MaxFiles+1)
	if _, err := reemplazo.Compile(context.Background(), reemplazo.Options{Find: "a", With: "b", Files: many}); !errors.As(err, &bad) {
		t.Errorf("demasiados archivos elegidos: %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []struct {
		name    string
		mode    string
		ctx     context.Context
		content string
		n       int
		fails   bool
	}{
		{"regex hasta el tope de la línea", reemplazo.ModeRegex, context.Background(), strings.Repeat("a", 1000), 1000, false},
		{"regex pasada", reemplazo.ModeRegex, context.Background(), strings.Repeat("a", 1001), 0, true},
		{"repartidas en líneas", reemplazo.ModeRegex, context.Background(), strings.Repeat("a\n", 1500), 1500, false},
		{"texto en una línea no tiene ese tope", reemplazo.ModeLiteral, context.Background(), strings.Repeat("a", 1500), 1500, false},
		{"plazo vencido", reemplazo.ModeRegex, cancelled, "a\n", 0, true},
	} {
		r, err := reemplazo.Compile(context.Background(), reemplazo.Options{Mode: c.mode, Find: "a", With: "b"})
		if err != nil {
			t.Fatal(err)
		}
		_, n, err := r.Apply(c.ctx, c.content, 1<<20)
		if (err != nil) != c.fails || n != c.n {
			t.Errorf("%s: n=%d %v", c.name, n, err)
		}
	}
}

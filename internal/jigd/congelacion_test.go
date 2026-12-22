package jigd

import (
	"context"
	"errors"
	"testing"
)

func TestFreezeGate(t *testing.T) {
	c := New("/no/existe.sock")
	c.RequireThaw(func(_ context.Context, project, trunk, _ string) (string, error) {
		switch {
		case project == "roto":
			return "", errors.New("sin base")
		case project == "app" && (trunk == "principal" || trunk == "v2"):
			return "Congelado.", nil
		}
		return "", nil
	})
	ctx := context.Background()
	files := []map[string]any{{"path": "a"}}
	for _, k := range []struct {
		name string
		ctx  context.Context
		op   string
		args map[string]any
		shut bool
	}{
		{"entrar archivos", ctx, "land", map[string]any{"project": "app", "files": files}, true},
		{"en un tronco secundario", ctx, "land", map[string]any{"project": "app", "files": files, "trunk": "v2"}, true},
		{"en otro tronco", ctx, "land", map[string]any{"project": "app", "files": files, "trunk": "v3"}, false},
		{"en el tronco de una propuesta", ctx, "land", map[string]any{"project": "app", "files": files, "trunk": "propuesta/4"}, false},
		{"otro proyecto", ctx, "land", map[string]any{"project": "otro", "files": files}, false},
		{"un ensayo", ctx, "land", map[string]any{"project": "app", "files": files, "dry_run": true}, false},
		{"la sonda sin archivos", ctx, "land", map[string]any{"project": "app", "files": []any{}}, false},
		{"revertir", ctx, "revert", map[string]any{"project": "app", "tx": uint64(3)}, true},
		{"unir un tronco", ctx, "graft", map[string]any{"project": "app"}, true},
		{"aprobar en el tronco de la llamada", WithTrunk(ctx, "v2"), "approve", map[string]any{"project": "app", "id": "1"}, true},
		{"un espejo que empuja", ctx, "git_push", map[string]any{"project": "app"}, true},
		{"leer", ctx, "log", map[string]any{"project": "app"}, false},
	} {
		var shut *ClosedGate
		if got := errors.As(c.freezeGate(k.ctx, k.op, k.args), &shut); got != k.shut {
			t.Errorf("%s: frenado=%v", k.name, got)
		}
	}
	if err := c.freezeGate(ctx, "land", map[string]any{"project": "roto", "files": files}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("si no se puede saber, no pasa: %v", err)
	}
}

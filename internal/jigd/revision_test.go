package jigd

import (
	"context"
	"errors"
	"testing"
)

func TestReviewGate(t *testing.T) {
	c := New("/no/existe.sock")
	c.RequireReview(func(_ context.Context, project string) (bool, error) {
		if project == "roto" {
			return false, errors.New("sin base")
		}
		return project == "app", nil
	})
	ctx := context.Background()
	files := []map[string]any{{"path": "a"}}
	for _, k := range []struct {
		name string
		ctx  context.Context
		op   string
		args map[string]any
		held bool
	}{
		{"entrar archivos", ctx, "land", map[string]any{"project": "app", "files": files}, true},
		{"otro proyecto", ctx, "land", map[string]any{"project": "otro", "files": files}, false},
		{"un ensayo", ctx, "land", map[string]any{"project": "app", "files": files, "dry_run": true}, false},
		{"un tronco aparte", ctx, "land", map[string]any{"project": "app", "files": files, "trunk": "p-1"}, false},
		{"la propuesta revisada", Reviewed(ctx), "land", map[string]any{"project": "app", "files": files}, false},
		{"leer", ctx, "log", map[string]any{"project": "app"}, false},
		{"una reversión con algo puesto a mano", ctx, "revert", map[string]any{"project": "app", "tx": uint64(3), "resolve": "a"}, true},
		{"un ensayo de reversión", ctx, "revert", map[string]any{"project": "app", "tx": uint64(3), "dry_run": true}, false},
		{"revertir en otro proyecto", ctx, "revert", map[string]any{"project": "otro", "tx": uint64(3)}, false},
	} {
		var held *ReviewError
		if got := errors.As(c.reviewGate(k.ctx, k.op, k.args), &held); got != k.held {
			t.Errorf("%s: detenido=%v", k.name, got)
		}
	}
	if err := c.reviewGate(ctx, "land", map[string]any{"project": "roto", "files": files}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("si no se puede saber, no pasa: %v", err)
	}
}

// Revertir un cambio entra solo; revertir una reversión vuelve a meter código y va por propuesta.
func TestRevertirConRevisionExigida(t *testing.T) {
	c := fakeJigd(t, func(_ string, args map[string]any) (any, *Error) { // @1 es un cambio y @2 lo revierte
		kind := map[string]any{"type": "land"}
		if args["tx"].(float64) == 2 {
			kind = map[string]any{"type": "revert", "of": 1}
		}
		return map[string]any{"tx": args["tx"], "kind": kind}, nil
	})
	c.RequireReview(func(_ context.Context, project string) (bool, error) { return project == "app", nil })
	for _, k := range []struct {
		project string
		tx      uint64
		held    bool
	}{{"app", 1, false}, {"app", 2, true}, {"otro", 2, false}} {
		// Confirmar que se borren muchos archivos no la convierte en algo puesto a mano.
		confirmed := c.reviewGate(context.Background(), "revert", map[string]any{"project": k.project, "tx": k.tx, "allow_mass_delete": true})
		if got := errors.As(confirmed, new(*ReviewError)); got != k.held || (!k.held && confirmed != nil) {
			t.Errorf("revertir @%d en %s confirmando el borrado: %v", k.tx, k.project, confirmed)
		}
		err := c.CheckRevert(context.Background(), k.project, k.tx)
		var held *ReviewError
		if errors.As(err, &held) != k.held || (!k.held && err != nil) {
			t.Errorf("revertir @%d en %s: %v", k.tx, k.project, err)
		}
	}
}

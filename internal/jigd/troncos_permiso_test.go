package jigd

import (
	"context"
	"testing"
)

func TestPuertaPorTronco(t *testing.T) {
	c := New("")
	c.RequireTrunk(func(_ context.Context, _, trunk string) (string, error) {
		if trunk == "v1" {
			return "", nil
		}
		return "no en " + trunk, nil
	})
	files := []map[string]any{{"path": "a"}}
	for _, x := range []struct {
		name, op, trunk string
		args            map[string]any
		closed          bool
	}{
		{"principal", "land", "", map[string]any{"files": files}, true},
		{"el permitido", "land", "v1", map[string]any{"files": files}, false},
		{"tronco de una propuesta", "land", "propuesta/3", map[string]any{"files": files}, false},
		{"la sonda sin archivos", "land", "", map[string]any{"files": []any{}}, false},
		{"revertir", "revert", "", map[string]any{}, true},
		{"vista previa", "graft", "", map[string]any{"dry_run": true}, false},
		{"leer", "log", "", map[string]any{}, false},
	} {
		x.args["project"] = "demo"
		if err := c.trunkGate(WithTrunk(context.Background(), x.trunk), x.op, x.args); (err != nil) != x.closed {
			t.Errorf("%s: %v", x.name, err)
		}
	}
}

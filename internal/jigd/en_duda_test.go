package jigd

import (
	"context"
	"errors"
	"testing"
)

// De un nombre en duda el cliente no lee ni escribe: solo pregunta qué hay y quita (o mira) el acceso anónimo.
func TestNombreEnDudaNoSeToca(t *testing.T) {
	c := fakeJigd(t, func(string, map[string]any) (any, *Error) { return map[string]any{}, nil })
	c.SetHeld([]string{"web"})
	ctx := context.Background()
	for _, tc := range []struct {
		op      string
		args    map[string]any
		blocked bool
	}{
		{"cat", map[string]any{"project": "web", "path": "a"}, true},
		{"log", map[string]any{"project": "web"}, true},
		{"events", map[string]any{"project": "web"}, true},
		{"project_copy", map[string]any{"project": "web", "as": "otro"}, true},
		{"project_access", map[string]any{"project": "web", "public": true}, true},
		{"project_access", map[string]any{"project": "web", "public": false}, false},
		{"project_access", map[string]any{"project": "web"}, false},
		{"project_info", map[string]any{"project": "web"}, false},
		{"cat", map[string]any{"project": "otro", "path": "a"}, false},
	} {
		err := c.Call(ctx, tc.op, tc.args, nil)
		if got := errors.Is(err, ErrUnavailable); got != tc.blocked {
			t.Errorf("%s %v: %v", tc.op, tc.args, err)
		}
	}
	c.SetHeld(nil)
	if err := c.Call(ctx, "cat", map[string]any{"project": "web", "path": "a"}, nil); err != nil {
		t.Errorf("ya decidido: %v", err)
	}
}

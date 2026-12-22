package jigd

import (
	"context"
	"testing"

	"jighub/internal/jigdtest"
)

// jigd recuerda la respuesta de `project_create` por `id`: dos clientes no pueden repetirlo.
func TestRequestIDsDoNotRepeatAcrossClients(t *testing.T) {
	ctx := context.Background()
	if x, y := New("x").requestID(ctx), New("x").requestID(ctx); x == y {
		t.Fatalf("dos clientes con el mismo id %q", x)
	}
	jd := jigdtest.Start(t)
	first, err := New(jd.Socket).ProjectCreate(ctx, "uno-"+t.Name(), map[string]string{"a.txt": "a\n"}, "u1", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(jd.Socket).ProjectCreate(ctx, "dos-"+t.Name(), map[string]string{"a.txt": "a\n"}, "u2", "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Project == second.Project {
		t.Fatalf("jigd devolvió la respuesta recordada de la primera petición: %s", first.Project)
	}
}

package jigd

import (
	"context"
	"reflect"
	"testing"
)

// `show` corta la lista de un cambio grande: las demás salen de `diff`, con los renombres como borrado y alta.
func TestAllChangesBeyondShow(t *testing.T) {
	calls := 0
	c := fakeJigd(t, func(op string, _ map[string]any) (any, *Error) {
		calls++
		return map[string]any{"files": []map[string]any{{"path": "a", "op": "modify"}, {"path": "c", "old_path": "b", "op": "rename"}}}, nil
	})
	whole := Show{Record: Record{Tx: 2, Files: 1}, Changes: []Change{{Path: "a", Op: "modify", Size: 7}}}
	got, err := c.AllChanges(context.Background(), "p", whole)
	if err != nil || calls != 0 || !reflect.DeepEqual(got, whole.Changes) {
		t.Fatalf("sin recorte no se pide nada: %v %d %v", got, calls, err)
	}
	whole.Files = 3
	got, err = c.AllChanges(context.Background(), "p", whole)
	want := []Change{{Path: "a", Op: "modify", Size: 7}, {Path: "b", Op: "delete", Size: -1}, {Path: "c", Op: "add", Size: -1}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("lista entera: %+v %v", got, err)
	}
}

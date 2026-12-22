package jigd

import (
	"context"
	"testing"
)

// TreePage manda limit y after y lee total y next; de un jig anterior llega la carpeta entera sin Total.
func TestTreePage(t *testing.T) {
	for _, viejo := range []bool{false, true} {
		c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
			if op != "tree" || args["limit"] != float64(1) || args["after"] != "a" || args["tx"] != float64(7) {
				t.Errorf("petición: %s %v", op, args)
			}
			if viejo {
				return map[string]any{"entries": []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}}}, nil
			}
			return map[string]any{"entries": []any{map[string]any{"name": "b"}}, "total": 3, "next": "b"}, nil
		})
		tr, err := c.TreePage(context.Background(), "p", 7, "", 1, "a")
		if err != nil {
			t.Fatal(err)
		}
		if viejo && (tr.Total != nil || tr.Next != nil || len(tr.Entries) != 2) {
			t.Errorf("jig viejo: %+v", tr)
		}
		if !viejo && (tr.Total == nil || *tr.Total != 3 || tr.Next == nil || *tr.Next != "b") {
			t.Errorf("jig con tramos: %+v", tr)
		}
	}
}

// StatHead deja en Matching el total del cambio, venga la lista recortada (files_total) o entera (jig anterior a limit).
func TestStatHead(t *testing.T) {
	file := map[string]any{"path": "a", "op": "add"}
	for _, viejo := range []bool{false, true} {
		c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
			if op != "diff" || args["stat"] != true || args["limit"] != float64(1) {
				t.Errorf("petición: %s %v", op, args)
			}
			if viejo {
				return map[string]any{"files": []any{file, file, file}, "matching": 3, "added": 9}, nil
			}
			return map[string]any{"files": []any{file}, "matching": 3, "files_total": 3, "truncated": true, "added": 9}, nil
		})
		d, err := c.StatHead(context.Background(), "p", uint64(2), "", 1)
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if viejo {
			want = 3
		}
		if d.Matching != 3 || d.Added != 9 || len(d.Files) != want || (d.FilesTotal == nil) != viejo {
			t.Errorf("viejo=%v: %+v", viejo, d)
		}
	}
}

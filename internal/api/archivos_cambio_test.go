package api_test

import (
	"fmt"
	"testing"

	"jighub/internal/api"
	"jighub/internal/conv"
)

// `show` de jig lista como mucho 1000 archivos: la ficha de un @N dice cuántos son y se llega a todos siguiendo el cursor.
func TestArchivosDeUnCambioGrandePaginados(t *testing.T) {
	const total = 1005
	name := func(i int) string { return fmt.Sprintf("src/f%04d.go", i) }
	f := setup(t)
	f.a.SetTools(api.Tools{Conv: conv.New(f.pool, f.q), JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "show":
			changes := []any{}
			for i := range 1000 {
				changes = append(changes, map[string]any{"op": "add", "path": name(i), "size": 7})
			}
			return map[string]any{"tx": 1, "parent": 0, "agent": "claude-ana", "kind": map[string]any{"type": "import"}, "files": total, "motive": "importa",
				"links": map[string]any{"in": []any{}, "out": []any{}}, "changes": changes}, ""
		case "diff":
			files := []any{}
			for i := range total {
				files = append(files, map[string]any{"path": name(i), "op": "add"})
			}
			return map[string]any{"files": files, "stat_only": true}, ""
		case "tree":
			entries := []any{}
			for i := range total {
				entries = append(entries, map[string]any{"name": fmt.Sprintf("f%04d.go", i), "kind": "file", "size": 10})
			}
			return map[string]any{"entries": entries}, ""
		}
		return nil, "InvalidArgument"
	})})
	base := "/api/v1/projects/acme/abierto/changes/1"

	code, obj, _, h := f.get(base, "")
	if code != 200 || obj["files"].(float64) != total || len(obj["changed_files"].([]any)) != 30 || obj["next_cursor"] == nil || h.Get("Link") == "" {
		t.Fatalf("primera página: %d %v %v", code, obj["files"], obj["next_cursor"])
	}

	sizes := map[string]float64{}
	n := 0
	url := base + "?limit=100"
	for range 20 {
		code, obj, _, _ := f.get(url, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", url, code, obj)
		}
		for _, v := range obj["changed_files"].([]any) {
			c := v.(map[string]any)
			sizes[c["path"].(string)] = c["size"].(float64)
			n++
		}
		next, _ := obj["next_cursor"].(string)
		if next == "" {
			break
		}
		url = base + "?limit=100&cursor=" + next
	}
	if n != total || len(sizes) != total || sizes[name(0)] != 7 || sizes[name(total-1)] != 10 {
		t.Fatalf("recorrido: %d filas, %d rutas, primero %v, último %v", n, len(sizes), sizes[name(0)], sizes[name(total-1)])
	}
	if code, obj, _, _ := f.get(base+"?cursor=bm8", ""); code != 400 || errCode(obj) != "invalid_cursor" {
		t.Fatalf("cursor ajeno: %d %v", code, obj)
	}
}

// Un renombre es un archivo, como en `…/diff`: `show` de jig lo da como un alta y una baja.
func TestRenombreDeUnCambioCuentaUnaVez(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{Conv: conv.New(f.pool, f.q), JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "show":
			return map[string]any{"tx": 1, "parent": 0, "agent": "claude-ana", "kind": map[string]any{"type": "land"}, "files": 3, "motive": "mueve",
				"links":   map[string]any{"in": []any{}, "out": []any{}},
				"changes": []any{map[string]any{"op": "delete", "path": "a.go"}, map[string]any{"op": "add", "path": "b.go", "size": 7}, map[string]any{"op": "modify", "path": "c.go", "size": 3}}}, ""
		case "diff":
			return map[string]any{"files": []any{map[string]any{"path": "b.go", "old_path": "a.go", "op": "rename"}, map[string]any{"path": "c.go", "op": "modify"}}, "stat_only": true}, ""
		}
		return nil, "InvalidArgument"
	})})
	code, obj, _, _ := f.get("/api/v1/projects/acme/abierto/changes/1", "")
	files, _ := obj["changed_files"].([]any)
	if code != 200 || obj["files"].(float64) != 2 || len(files) != 2 || obj["next_cursor"] != nil {
		t.Fatalf("%d %v", code, obj)
	}
	if c := files[0].(map[string]any); c["op"] != "rename" || c["path"] != "b.go" || c["old_path"] != "a.go" || c["size"].(float64) != 7 {
		t.Fatalf("renombre: %v", c)
	}
}

package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// lineasJig: main.go nació en @1 con una línea y en @3 la reescribieron.
func lineasJig(op string, args map[string]any) (any, string) {
	switch op {
	case "log":
		rec := func(tx int) map[string]any {
			return map[string]any{"tx": tx, "agent": "claude-ana", "motive": "cambio secreto", "task": "t", "time_unix_ms": 1797865682778, "kind": map[string]any{"type": "land"}}
		}
		return map[string]any{"project": "x", "tip": 3, "records": []any{rec(3), rec(1)}}, ""
	case "diff":
		if args["tx"].(float64) == 1 {
			return map[string]any{"files": []any{map[string]any{"path": "main.go", "op": "add", "added": 1, "diff": "@@ -0,0 +1 @@\n+viejo\n"}}}, ""
		}
		return map[string]any{"files": []any{map[string]any{"path": "main.go", "op": "modify", "added": 1, "removed": 1, "diff": "@@ -1 +1 @@\n-viejo\n+hola\n"}}}, ""
	}
	return jigHandler(op, args)
}

func TestHistoriaDeLineas(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, lineasJig)
	base := "/api/v1/projects/acme/abierto/line-history"

	code, obj, _, _ := f.get(base+"?path=main.go&lines=1", "")
	if code != 200 {
		t.Fatalf("%d %v", code, obj)
	}
	changes := obj["changes"].([]any)
	if len(changes) != 2 || obj["stop"] != "born" || obj["next"] != nil {
		t.Fatalf("%v", obj)
	}
	first := changes[0].(map[string]any)
	if rows := first["rows"].([]any); first["motive"] != "cambio secreto" || len(rows) != 2 || rows[0].(map[string]any)["kind"] != "del" || rows[1].(map[string]any)["text"] != "hola" {
		t.Errorf("primer cambio: %v", first)
	}
	if changes[1].(map[string]any)["born"] != true {
		t.Errorf("el último es el que la escribió: %v", changes[1])
	}
	for q, want := range map[string]int{
		"?lines=1": 400, "?path=main.go": 400, "?path=main.go&lines=a": 400, "?path=main.go&lines=1-5000": 400,
		"?path=../x&lines=1": 400, "?path=main.go&lines=9": 422,
	} {
		if code, _, _, _ := f.get(base+q, ""); code != want {
			t.Errorf("%s: %d, quería %d", q, code, want)
		}
	}
}

// En un proyecto privado, sin permiso responde como lo que no existe y sin motivos ni código.
func TestHistoriaDeLineasEnPrivado(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, lineasJig)
	url := "/api/v1/projects/acme/cerrado/line-history?path=main.go&lines=1"

	code, obj, _, _ := f.get(url, "")
	if code != 404 || obj["changes"] != nil {
		t.Fatalf("anónimo: %d %v", code, obj)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _, h := f.get(url, ana)
	if code != 200 || len(obj["changes"].([]any)) != 2 {
		t.Fatalf("con permiso: %d %v", code, obj)
	}
	if cc := h.Get("Cache-Control"); strings.Contains(cc, "public") {
		t.Errorf("lo privado no se guarda en público: %q", cc)
	}
	sinLeer := f.token(t, f.ana, f.ana, authz.UserRead)
	if code, obj, _, _ := f.get(url, sinLeer); code == 200 || obj["changes"] != nil {
		t.Errorf("un token sin project.read no la lee: %d %v", code, obj)
	}
}

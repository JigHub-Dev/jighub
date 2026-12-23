package api_test

import "testing"

func TestChangesOfOtherTrunk(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		if op == "log" {
			if args["trunk"] != "v1" {
				return nil, "InvalidArgument"
			}
			return map[string]any{"project": "abierto", "tip": 3, "records": []any{
				map[string]any{"tx": 2, "parent": 1, "agent": "claude-ana", "kind": map[string]any{"type": "land"}, "motive": "arreglo", "task": "login", "files": 1},
			}}, ""
		}
		return jigHandler(op, args)
	})
	base := "/api/v1/projects/acme/abierto/changes?trunk=v1"
	code, o, arr, _ := f.get(base, "")
	if code != 200 || len(arr) != 1 || arr[0].(map[string]any)["motive"] != "arreglo" {
		t.Fatalf("historia de v1: %d %v %v", code, o, arr)
	}
	if code, o, _, _ = f.get(base+"&label=bug", ""); code != 422 {
		t.Fatalf("etiqueta fuera de principal: %d %v", code, o)
	}
}

package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// Revertir en un tronco de versión y repetir un injerto que allí se deshizo: lo que llega a jig lleva `trunk` y `again`, y fuera
// de un tronco de versión abierto no se escribe nada.
func TestRevertirEnTroncoYRepetirInjerto(t *testing.T) {
	f := setup(t)
	var reverted, grafted []map[string]any
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		onV1 := args["trunk"] == "v1"
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{"revert"}}, ""
		case "trunks":
			return map[string]any{"trunks": []any{
				map[string]any{"name": "principal", "state": "abierto", "tip": 3},
				map[string]any{"name": "v1", "pending_graft": map[string]any{}, "state": "abierto", "tip": 3, "origin": map[string]any{"trunk": "principal", "tx": 1}},
				map[string]any{"name": "vieja", "pending_graft": map[string]any{}, "state": "cerrado", "tip": 1, "origin": map[string]any{"trunk": "principal", "tx": 1}},
				map[string]any{"name": "propuesta/1", "pending_graft": map[string]any{}, "state": "abierto", "tip": 1, "origin": map[string]any{"trunk": "principal", "tx": 1}},
			}}, ""
		case "show":
			out := map[string]any{"tx": args["tx"], "parent": args["tx"].(float64) - 1, "kind": map[string]any{"type": "land"}, "motive": "arregla el login"}
			if !onV1 { // principal@2 se llevó a v1 como v1@2
				out["server_saw"] = map[string]any{"grafted_to": []any{map[string]any{"trunk": "v1", "tx": 2, "from": 2, "to": 2, "exact": true}}}
			}
			return out, ""
		case "diff":
			return map[string]any{"files": []any{map[string]any{"path": "main.go", "op": "modify"}}}, ""
		case "approvals":
			return map[string]any{"approvals": []any{}}, ""
		case "log": // en v1, @3 deshizo v1@2
			records := []any{}
			if onV1 && args["kind"] == "revert" {
				records = append(records, map[string]any{"tx": 3, "parent": 2, "kind": map[string]any{"type": "revert", "of": 2}})
			}
			return map[string]any{"tip": 3, "records": records}, ""
		case "revert":
			if args["dry_run"] == true {
				return map[string]any{"dry_run": true, "clean": true, "tip": 3}, ""
			}
			reverted = append(reverted, args)
			return map[string]any{"landed": true, "tx": 4, "reverts": args["tx"]}, ""
		case "graft":
			grafted = append(grafted, args)
			return map[string]any{"landed": true, "tx": 4}, ""
		}
		return nil, "InvalidArgument"
	})})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	const revert = "/api/v1/projects/acme/cerrado/changes/2/revert"

	for trunk, want := range map[string]int{"propuesta/1": 404, "no-existe": 404, "vieja": 409} {
		if code, o, _ := f.send("POST", revert, tok, `{"motive":"x","trunk":"`+trunk+`"}`); code != want {
			t.Errorf("tronco %s: %d %v", trunk, code, o)
		}
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _ := f.send("POST", revert, reader, `{"motive":"x","trunk":"v1"}`); code != 403 {
		t.Errorf("sin project.land: %d %v", code, o)
	}
	if len(reverted) != 0 {
		t.Fatalf("nada de esto debía escribir: %v", reverted)
	}
	code, o, _ := f.send("POST", revert, tok, `{"motive":"rompe la 1.0","trunk":"v1"}`)
	if code != 200 || o["trunk"] != "v1" || o["tx"] != float64(4) {
		t.Fatalf("revertir en v1: %d %v", code, o)
	}
	if len(reverted) != 1 || reverted[0]["trunk"] != "v1" || reverted[0]["tx"] != float64(2) {
		t.Fatalf("lo mandado a jig: %v", reverted)
	}

	const graft = "/api/v1/projects/acme/cerrado/changes/2/graft"
	if code, o, _ := f.send("POST", graft, tok, `{"trunk":"v1","motive":"otra vez"}`); code != 409 || errCode(o) != "conflict" || len(grafted) != 0 {
		t.Fatalf("deshecho allí, sin again: %d %v %v", code, o, grafted)
	}
	code, o, _ = f.send("POST", graft, tok, `{"trunk":"v1","motive":"otra vez","again":true}`)
	if code != 200 || o["tx"] != float64(4) || len(grafted) != 1 || grafted[0]["again"] != true || grafted[0]["trunk"] != "v1" {
		t.Fatalf("con again: %d %v %v", code, o, grafted)
	}
}

package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// POST …/reverts: pide `project.land`, ensaya sin escribir, entra del más nuevo al más viejo y dice qué quedó sin revertir.
func TestRevertManyAPI(t *testing.T) {
	f := setup(t)
	var sent []float64
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{"revert"}}, ""
		case "approvals":
			return map[string]any{"approvals": []any{}}, ""
		case "log":
			tx := args["from"].(float64)
			return map[string]any{"tip": 3, "records": []any{map[string]any{"tx": tx, "parent": tx - 1, "kind": map[string]any{"type": "land"}, "motive": "m", "agent": "luis"}}}, ""
		case "revert":
			tx := args["tx"].(float64)
			if args["dry_run"] == true {
				path := "a.go"
				if tx == 3 {
					path = "b.go"
				}
				return map[string]any{"dry_run": true, "clean": true, "tip": 3, "files": []any{map[string]any{"path": path, "op": "modify"}}}, ""
			}
			sent = append(sent, tx)
			if tx == 2 {
				return nil, "CheckFailed"
			}
			return map[string]any{"landed": true, "tx": 4, "reverts": tx}, ""
		}
		return nil, "InvalidArgument"
	})})
	url := "/api/v1/projects/acme/cerrado/reverts"

	if code, _, _ := f.send("POST", url, "", `{"changes":"2 3","motive":"x"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _ := f.send("POST", url, reader, `{"changes":"2 3","motive":"x"}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("sin project.land: %d %v", code, o)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, o, _ := f.send("POST", url, tok, `{"changes":"2 3"}`); code != 422 || errCode(o) != "invalid" {
		t.Fatalf("sin motivo: %d %v", code, o)
	}
	code, o, _ := f.send("POST", url, tok, `{"changes":"2 3","dry_run":true}`)
	if code != 200 || o["dry_run"] != true || len(o["changes"].([]any)) != 2 || o["seen"] == "" || len(sent) != 0 {
		t.Fatalf("ensayo: %d %v %v", code, o, sent)
	}
	if code, o, _ := f.send("POST", url, tok, `{"changes":"2 3","motive":"x","seen":"otra"}`); code != 409 || errCode(o) != "preview_changed" || len(sent) != 0 {
		t.Fatalf("vista vieja: %d %v", code, o)
	}
	code, o, _ = f.send("POST", url, tok, `{"changes":"2 3","motive":"rompen"}`)
	if code != 200 || o["reverted"] != float64(1) || o["not_reverted"] != float64(1) || len(sent) != 2 || sent[0] != 3 {
		t.Fatalf("a mitad: %d %v %v", code, o, sent)
	}
	last := o["changes"].([]any)[1].(map[string]any)
	if last["tx"] != float64(2) || last["state"] != "failed" || last["reason"] == "" {
		t.Fatalf("el que no entró: %v", last)
	}
}

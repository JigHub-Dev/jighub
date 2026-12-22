package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// POST …/changes/{tx}/revert: pide `project.land`, ensaya sin escribir y entra con el `revert` de jig.
func TestRevertAPI(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{"revert"}}, ""
		case "show":
			return map[string]any{"tx": args["tx"], "parent": args["tx"].(float64) - 1, "kind": map[string]any{"type": "land"}, "motive": "arregla el login"}, ""
		case "diff":
			return map[string]any{"files": []any{map[string]any{"path": "main.go", "op": "modify"}}}, ""
		case "revert":
			if args["dry_run"] == true {
				return map[string]any{"dry_run": true, "clean": false, "tip": 3, "conflicts": []any{map[string]any{"path": "main.go", "base_hash": "a", "mine_hash": "b", "theirs_hash": "c", "txs": []int{3}}}}, ""
			}
			sent = append(sent, args)
			return map[string]any{"landed": true, "tx": 4, "reverts": args["tx"]}, ""
		}
		return nil, "InvalidArgument"
	})})
	url := "/api/v1/projects/acme/cerrado/changes/2/revert"

	if code, _, _ := f.send("POST", url, "", `{"motive":"x"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _ := f.send("POST", url, reader, `{"motive":"x"}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("sin project.land: %d %v", code, o)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, o, _ := f.send("POST", url, tok, `{}`); code != 422 || errCode(o) != "invalid" {
		t.Fatalf("sin motivo: %d %v", code, o)
	}
	code, o, _ := f.send("POST", url, tok, `{"dry_run":true}`)
	if code != 200 || o["clean"] != false || len(o["conflicts"].([]any)) != 1 {
		t.Fatalf("ensayo: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("nada de esto debía escribir: %v", sent)
	}
	code, o, _ = f.send("POST", url, tok, `{"motive":"rompe el acceso"}`)
	if code != 200 || o["tx"] != float64(4) || o["reverts"] != float64(2) || o["pending_approval"] != false {
		t.Fatalf("revertir: %d %v", code, o)
	}
	if len(sent) != 1 || sent[0]["motive"] != "rompe el acceso" || sent[0]["agent"] != "ana" || sent[0]["tx"] != float64(2) {
		t.Fatalf("lo mandado a jig: %v", sent)
	}
	if code, o, _ := f.send("POST", "/api/v1/projects/acme/cerrado/changes/1/revert", tok, `{"motive":"x"}`); code != 422 || errCode(o) != "no_parent" {
		t.Fatalf("el primer cambio: %d %v", code, o)
	}
}

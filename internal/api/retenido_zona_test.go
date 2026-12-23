package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// Al revertir varios, el que retiene una zona protegida dice cuál es y qué hacer, como al escribir.
func TestRevertirVariosRetenidoDiceQueHacer(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{"revert"}}, ""
		case "approvals":
			return map[string]any{"approvals": []any{}}, ""
		case "approval":
			return map[string]any{"id": "A1", "state": "pending", "reasons": []any{map[string]any{"kind": "zone", "zone": "nucleo"}}}, ""
		case "log":
			tx := args["from"].(float64)
			return map[string]any{"tip": 3, "records": []any{map[string]any{"tx": tx, "parent": tx - 1, "kind": map[string]any{"type": "land"}, "motive": "m", "agent": "luis"}}}, ""
		case "revert":
			if args["dry_run"] == true {
				return map[string]any{"dry_run": true, "clean": true, "tip": 3, "files": []any{map[string]any{"path": "a.go", "op": "modify"}}}, ""
			}
			return map[string]any{"landed": false, "pending": map[string]any{}, "approval": "A1"}, ""
		}
		return nil, "InvalidArgument"
	})})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	code, o, _ := f.send("POST", "/api/v1/projects/acme/cerrado/reverts", tok, `{"changes":"2","motive":"rompe"}`)
	if code != 200 || o["pending"] != float64(1) {
		t.Fatalf("revertir: %d %v", code, o)
	}
	step := o["changes"].([]any)[0].(map[string]any)
	next, _ := step["next"].(string)
	if step["state"] != "pending" || !strings.Contains(next, "«nucleo»") || !strings.Contains(next, "approvals/A1/withdraw") {
		t.Fatalf("lo retenido: %v", step)
	}
}

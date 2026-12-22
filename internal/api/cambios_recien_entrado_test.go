package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// La lista justo tras el land: el índice todavía no tiene el @N, y aun así sale (con sesión o sin ella).
func TestLaListaTraeElCambioRecienEntrado(t *testing.T) {
	log := func(op string, args map[string]any) (any, string) {
		if op != "log" {
			return jigHandler(op, args)
		}
		rec := map[string]any{"tx": 1, "parent": 0, "agent": "otro", "kind": map[string]any{"type": "land"}, "files": 1, "motive": "cambio", "time_unix_ms": 1797865682778}
		return map[string]any{"project": "abierto", "tip": 1, "records": []any{rec}}, ""
	}
	f := setup(t)
	f.withToolsJig(t, log)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	for _, tk := range []string{tok, ""} {
		code, obj, arr, _ := f.get("/api/v1/projects/acme/abierto/changes", tk)
		if code != 200 || len(arr) != 1 || arr[0].(map[string]any)["tx"].(float64) != 1 {
			t.Fatalf("recién entrado: %d %v", code, obj)
		}
		if _, err := f.pool.Exec(t.Context(), "DELETE FROM trunk_index; DELETE FROM trunk_index_state"); err != nil {
			t.Fatal(err)
		}
	}
}

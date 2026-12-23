package api_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

// La lista de corridas dice, como la web, qué @N cubrió cada una y cuántas pruebas fallaron; de las que jig ya no guarda
// quedan las que jighub vio, sin esos dos datos.
func TestCorridasConLoCubiertoYLosFallos(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, _ map[string]any) (any, string) {
		if op != "runs" {
			return nil, "InvalidArgument"
		}
		return map[string]any{"tip": 12, "runs": []any{map[string]any{"run_id": 7, "scope": "full", "tip": 12, "ok": false,
			"started_ms": 1797865680000, "finished_ms": 1797865682000, "covers": map[string]any{"from": 11, "to": 12},
			"counts": map[string]any{"fail": 2, "flaky": 1}}}}, ""
	})
	ctx := context.Background()
	// La de 1797865681000 es la misma corrida de jig vista por jighub: no sale dos veces.
	for _, ms := range []int64{1797865000000, 1797865681000} {
		if err := f.q.RecordVerifyRun(ctx, store.RecordVerifyRunParams{ProjectID: f.priv.ID, RunMs: ms, Ok: true, Scope: "affected", Tip: 10}); err != nil {
			t.Fatal(err)
		}
	}
	code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/verification/runs", f.token(t, f.ana, f.ana, "project.read"))
	data, _ := obj["data"].([]any)
	if code != 200 || len(data) != 2 {
		t.Fatalf("corridas: %d %v", code, obj)
	}
	nueva, _ := data[0].(map[string]any)
	covers, _ := nueva["covers"].(map[string]any)
	if nueva["run_id"] != float64(7) {
		t.Errorf("sin el número de la corrida: %v", nueva)
	}
	if nueva["failed"] != float64(2) || nueva["flaky"] != float64(1) || nueva["duration_ms"] != float64(2000) || covers["from"] != float64(11) || covers["to"] != float64(12) {
		t.Errorf("la de jig: %v", nueva)
	}
	vieja, _ := data[1].(map[string]any)
	if vieja["tip"] != float64(10) || vieja["run_id"] != nil || vieja["failed"] != nil || vieja["covers"] != nil {
		t.Errorf("la que solo vio jighub: %v", vieja)
	}
}

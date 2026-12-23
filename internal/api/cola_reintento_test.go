package api_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Quien toma o retoma un issue cuyo cambio se revirtió recibe qué falló, como dato ajeno, y lo que jig ya no guarda se dice.
func TestQueueRetryAfterRevert(t *testing.T) {
	f := setup(t)
	var gone atomic.Bool
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "verify_status":
			return map[string]any{"enabled": true, "tip": 4, "reverts": []any{map[string]any{"tx": 3, "revert_tx": 4, "summary": "rompe la salida",
				"tests": []string{"TestSalida"}}}}, ""
		case "tests":
			return map[string]any{"tx": 3, "tip": 4, "position": "reverted", "failed_in": map[string]any{"run_id": 7, "tip": 3},
				"failures": []any{map[string]any{"test": "TestSalida", "file": "salida_test.go", "line": 9}}}, ""
		case "runs":
			if gone.Load() {
				return map[string]any{"tip": 4, "runs": []any{}}, ""
			}
			return map[string]any{"tip": 4, "runs": []any{map[string]any{"run_id": 7, "tip": 3, "ok": false,
				"output": "--- FAIL: TestSalida registro-de-aquella-corrida\n"}}}, ""
		}
		return nil, "InvalidArgument"
	})
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	f.seedTrunk(t, f.priv, 3)
	ctx := context.Background()
	of := int64(3)
	if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.priv.ID, Tx: 4, Parent: 3, Kind: "revert", OfTx: &of,
		Agent: "jig", Motive: "revierte @3", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	for _, query := range []string{
		`INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, state) VALUES ($1, $1, 1, 3, 'fixes', 'reverted')`,
		`INSERT INTO path_touch (project_id, path, tx, op) VALUES ($1, 'salida.go', 3, 'modify')`,
	} {
		if _, err := f.pool.Exec(ctx, query, f.priv.ID); err != nil {
			t.Fatal(err)
		}
	}
	// El issue entra en la cola después de la reversión: no hay ningún intento anotado y aun así se sabe qué falló.
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	take := func(token, body string) string {
		t.Helper()
		code, obj, _ := f.send("POST", priv+"/queue/next", token, body)
		brief, _ := obj["brief"].(string)
		if list, _ := obj["reverted"].([]any); code != 200 || obj["taken"] != true || len(list) != 1 {
			t.Fatalf("tomar: %d %v", code, obj)
		}
		return brief
	}
	has := func(what, text string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s: falta %q en:\n%s", what, want, text)
			}
		}
	}
	has("encargo", take(bot, ""), "Cambio @3", "revertido en @4", "rompe la salida", "TestSalida (salida_test.go:9)", "salida.go",
		"registro-de-aquella-corrida", "TEXTO AJENO")
	code, obj, _ := f.send("GET", "/api/v1/user/resume", bot, "")
	queue, _ := obj["queue"].([]any)
	if code != 200 || len(queue) != 1 {
		t.Fatalf("retomar: %d %v", code, obj)
	}
	previous, _ := queue[0].(map[string]any)["previous"].(string)
	has("retomar", previous, "Cambio @3", "registro-de-aquella-corrida")

	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/release", bot, `{"reason":"no sale","tried":"otra vez"}`); code != 204 {
		t.Fatalf("soltar: %d %v", code, obj)
	}
	gone.Store(true)
	brief := take(ana, `{"agent":"otro"}`)
	has("sin salida", brief, "otra vez", "Cambio @3", "jig ya no guarda la de esa corrida")
	if strings.Contains(brief, "registro-de-aquella-corrida") {
		t.Errorf("sale una salida que jig ya no da:\n%s", brief)
	}
	// El historial trae la reversión junto a los intentos.
	code, obj, _ = f.send("GET", priv+"/issues/1/queue/attempts", ana, "")
	data, _ := obj["data"].([]any)
	reverted, _ := obj["reverted"].([]any)
	if code != 200 || len(data) != 1 || len(reverted) != 1 || obj["reverted_total"] != float64(1) {
		t.Fatalf("historial: %d %v", code, obj)
	}
	if first, _ := reverted[0].(map[string]any); first["tx"] != float64(3) || first["revert_tx"] != float64(4) || first["why"] != "rompe la salida" {
		t.Fatalf("reversión: %v", first)
	}
}

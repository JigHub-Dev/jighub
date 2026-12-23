package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
)

// GET …/agents/{agente}/revertible: lo suyo que sigue en pie por tandas para `POST …/reverts`; a un agente, 403.
func TestAgentRevertibleAPI(t *testing.T) {
	f := setup(t)
	f.botEnCerrado(t, "contributor")
	ctx := context.Background()
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const change = `INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, $2, 0, $3, $4, $5, 'm', 't', 'd', 1, false, now() - interval '1 hour')`
	for tx := 1; tx <= 23; tx++ {
		run(change, f.priv.ID, tx, "land", nil, f.bot.Handle)
		run(`INSERT INTO change_authorship (project_id, trunk, tx, author_id, source) VALUES ($1, '', $2, $3, 'token')`, f.priv.ID, tx, f.bot.ID)
	}
	// @23 revertido; @22 revertido y repuesto (se revirtió su reversión), así que sigue en pie.
	run(change, f.priv.ID, 24, "revert", 23, "ana")
	run(change, f.priv.ID, 25, "revert", 22, "ana")
	run(change, f.priv.ID, 26, "revert", 25, "ana")

	url := "/api/v1/agents/" + f.bot.Handle + "/revertible"
	if code, _, _, _ := f.get(url, ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	botTok := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, o, _, _ := f.get(url, botTok); code != 403 || errCode(o) != "people_only" {
		t.Fatalf("un agente: %d %v", code, o)
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _, _ := f.get(url, reader); code != 200 || len(o["projects"].([]any)) != 0 || o["closed"] != float64(1) {
		t.Fatalf("sin project.land: %d %v", code, o)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	code, o, _, _ := f.get(url, tok)
	if code != 200 || len(o["projects"].([]any)) != 1 {
		t.Fatalf("la persona: %d %v", code, o)
	}
	p := o["projects"].([]any)[0].(map[string]any)
	changes, batches := p["changes"].([]any), p["batches"].([]any)
	if len(changes) != 22 || changes[0].(map[string]any)["change"] != float64(22) || len(batches) != 2 || batches[1] != "@1 @2" {
		t.Fatalf("en pie: %v %v", len(changes), batches)
	}
}

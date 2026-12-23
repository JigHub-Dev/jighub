package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
)

// La previsión del enjambre: con pocos datos no hay hora y se dice por qué; con ellos, cuándo se vacía la cola y se agota el
// presupuesto. Es de los miembros: a quien no lo es no le llega ni por el enjambre ni por el parte.
func TestPrevisionDelEnjambre(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigAtascado)
	f.withIssues()
	f.a.SetBudgets(&presupuesto.Service{Q: f.q})
	f.botEnCerrado(t, "contributor")
	ctx := context.Background()
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	for _, title := range []string{"Uno", "Dos"} {
		if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"`+title+`"}`); code != 201 {
			t.Fatalf("issue: %d %v", code, obj)
		}
	}
	run(`INSERT INTO issue_queue (issue_id, project_id) SELECT id, project_id FROM issues WHERE project_id = $1`, f.priv.ID)
	// Presupuesto del mes: lo gastado abajo son 3000 y quedan 100, que al ritmo declarado son unos minutos.
	const budget = `INSERT INTO token_budgets (project_id, account_id, period, tokens, since) VALUES ($1, NULL, 'month', 3100, now() - interval '1 day')`
	run(budget, f.priv.ID)
	run(budget, f.pub.ID)

	forecast := func(path, token string) (map[string]any, string) {
		t.Helper()
		code, obj, _, _ := f.get(path, token)
		if code != 200 {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
		raw, _ := json.Marshal(obj)
		out, _ := obj["forecast"].(map[string]any)
		return out, string(raw)
	}

	// Sin terminadas ni gasto: ninguna hora.
	got, raw := forecast(priv+"/swarm", ana)
	queue, _ := got["queue"].(map[string]any)
	if queue == nil || queue["pending"] != float64(2) || queue["empty_at"] != nil || !strings.Contains(queue["summary"].(string), "al menos 5") {
		t.Fatalf("pocos datos: %s", raw)
	}
	if b := got["budgets"].([]any)[0].(map[string]any); b["state"] != "insufficient_data" || b["exhausted_at"] != nil {
		t.Errorf("presupuesto con pocos datos: %s", raw)
	}

	run(`INSERT INTO issue_queue_done (project_id, issue_id, holder_user, taken_at, holder, done_at)
		SELECT $1, i.id, $2, now() - interval '3 hours', 'claude-ana', now() - make_interval(mins => n * 10)
		FROM issues i, generate_series(0, 5) n WHERE i.project_id = $1 AND i.number = 1`, f.priv.ID, f.bot.ID)
	run(`INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, updated_at)
		SELECT $1, $2, 'k' || n, current_date, 'm', 1000, 0, 0, 0, now() - make_interval(hours => n) FROM generate_series(0, 2) n`, f.priv.ID, f.bot.ID)

	got, raw = forecast(priv+"/swarm", ana)
	queue = got["queue"].(map[string]any)
	if queue["empty_at"] == nil || queue["done"] != float64(6) || queue["per_hour"] != float64(2) {
		t.Errorf("cola: %s", raw)
	}
	spend, _ := got["spend"].(map[string]any)
	if spend == nil || spend["sends"] != float64(3) || spend["per_hour"] == nil {
		t.Errorf("gasto: %s", raw)
	}
	b := got["budgets"].([]any)[0].(map[string]any)
	if b["scope"] != "project" || b["state"] != "estimate" || b["exhausted_at"] == nil || b["remaining"] != float64(100) {
		t.Errorf("presupuesto: %s", raw)
	}

	_, raw = forecast(priv+"/swarm/report", ana)
	if !strings.Contains(raw, `"exhausted_at"`) || !strings.Contains(raw, `"empty_at"`) {
		t.Errorf("parte: %s", raw)
	}
	base := f.servidor(t)
	if status, out := jhDe(t, base, ana)("enjambre", "acme/cerrado"); status != 0 || !strings.Contains(out, "Cuánto queda (estimación)") || !strings.Contains(out, "se vaciaría hacia el") {
		t.Errorf("jh enjambre: %d %s", status, out)
	}

	// Quien no es miembro no ve la previsión, ni de un público; del privado, nada.
	nora, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	outside := f.token(t, nora, nora, authz.ProjectRead, authz.UserRead)
	for name, token := range map[string]string{"sin token": "", "no miembro": outside} {
		if got, raw := forecast(pub+"/swarm", token); got != nil {
			t.Errorf("%s: %s", name, raw)
		}
	}
	if code, obj, _, _ := f.get(priv+"/swarm", outside); code != 404 || obj["forecast"] != nil {
		t.Errorf("privado sin acceso: %d %v", code, obj)
	}
}

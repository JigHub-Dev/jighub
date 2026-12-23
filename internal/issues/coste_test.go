package issues_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
)

// El coste de un plan: tomas y relevos de la cola, los cambios que arreglan o salen de cada tarea y el gasto con su @N. La
// simple mención y lo enviado sin @N no se atribuyen.
func TestCostAddsUpOnlyWhatIsKnown(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	if _, err := e.svc.CreatePlan(ctx, e.cp, ana, issues.PlanInput{Title: "Plan", Tasks: []issues.PlanTask{
		{ID: "a", Title: "Parte A", Queue: true},
		{ID: "b", Title: "Parte B"},
	}}); err != nil {
		t.Fatal(err)
	}
	if got := e.take(t, "agente-1"); got == nil || got.Issue.Number != 2 {
		t.Fatalf("toma: %+v", got)
	}
	relay := issues.Releaser{User: e.ana.ID, Agent: "agente-1", Tried: "la mitad", Remaining: "la otra mitad"}
	if err := e.svc.Release(ctx, e.cp, 2, ana, relay, "sin contexto"); err != nil {
		t.Fatal(err)
	}
	if got := e.take(t, "agente-2"); got == nil || got.Issue.Number != 2 {
		t.Fatalf("relevo: %+v", got)
	}
	e.land(t, 1, "land", "fixes #2", "", nil)
	e.land(t, 2, "land", "como en #2", "otra cosa", nil)
	e.land(t, 3, "land", "segunda parte", "arregla #3", nil)
	sync := func(tip uint64) {
		t.Helper()
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	sync(3)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE issue_queue_done SET added_at = now() - interval '1 hour'")
	for key, x := range map[string]struct {
		tx     any
		tokens int
	}{"a": {1, 100}, "b": {2, 50}, "c": {3, 7}, "d": {nil, 1000}} {
		exec(`INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, change_tx)
			VALUES ($1, $2, $3, $4, 'm', $5, 0, 0, 0, $6)`, e.proj.ID, e.bot.ID, key, time.Now().UTC(), x.tokens, x.tx)
	}

	got, err := e.svc.Cost(ctx, e.cp, 1)
	if err != nil || len(got.Tasks) != 2 {
		t.Fatalf("coste: %+v %v", got, err)
	}
	a, b, total := got.Tasks[0], got.Tasks[1], got.Total
	if a.Takes != 2 || a.Relays != 1 || a.Finished != 1 || a.Failed != 0 || a.Changes != 1 || a.Tokens != 100 || a.Mentions != 1 ||
		!slices.Equal(a.Agents, []string{"agente-1", "agente-2"}) {
		t.Fatalf("parte A: %+v", a)
	}
	if d, known := a.QueueToLand(); !known || d < 50*time.Minute {
		t.Fatalf("de la cola a entrar: %v %v", d, known)
	}
	if b.Takes != 0 || b.Changes != 1 || b.Tokens != 7 || !b.EnteredAt.IsZero() {
		t.Fatalf("parte B, que sale de su tarea y sigue abierta: %+v", b)
	}
	if total.Changes != 2 || total.Tokens != 107 || total.Takes != 2 || len(got.Unknown()) < 2 {
		t.Fatalf("total: %+v %v", total, got.Unknown())
	}

	top, err := e.svc.TopCosts(ctx, e.cp, 30)
	if err != nil {
		t.Fatal(err)
	}
	if top.Declared != 1157 || top.Attributed != 107 || top.Unattributed() != 1050 || len(top.Rows) != 2 ||
		top.Rows[0].Number != 2 || top.Rows[0].Tokens != 100 || top.Rows[0].Relays != 1 || top.Rows[1].Number != 3 {
		t.Fatalf("los más caros: %+v", top)
	}

	of := int64(1)
	e.land(t, 4, "revert", "revierte @1", "", &of)
	sync(4)
	got, err = e.svc.Cost(ctx, e.cp, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total.Reverted != 1 || got.Total.Tokens != 107 || !got.Total.EnteredAt.IsZero() {
		t.Fatalf("tras revertir: %+v", got.Total)
	}
}

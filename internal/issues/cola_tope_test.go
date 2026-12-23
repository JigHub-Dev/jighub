package issues_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Pasado el tope de tokens declarados se avisa una vez y la tarea no se vuelve a repartir hasta que alguien la vuelva a poner.
func TestQueueCapOfDeclaredTokens(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	var told []issues.QueueMove
	e.svc.OnQueueMove = func(_ context.Context, _ conv.Project, m issues.QueueMove) {
		if m.Kind == issues.MoveCapped {
			told = append(told, m)
		}
	}
	if err := e.svc.SetQueueCap(ctx, e.cp, 1, issues.QueueCap{MaxTokens: -1}); !errors.Is(err, issues.ErrQueueCap) {
		t.Fatalf("un tope negativo: %v", err)
	}
	if err := e.svc.SetQueueCap(ctx, e.cp, 1, issues.QueueCap{MaxTokens: 100}); err != nil {
		t.Fatal(err)
	}
	got := e.take(t, "uno")
	if got == nil || got.Cap.MaxTokens != 100 || got.Cap.Tokens != 0 {
		t.Fatalf("el tope va en el encargo: %+v", got)
	}
	say := func(tokens int64) {
		t.Helper()
		if _, err := e.svc.SaveTaken(ctx, e.cp, 1, e.taker(t, "uno"), issues.WorkState{Tokens: tokens}); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.SweepQueue(ctx); err != nil {
			t.Fatal(err)
		}
	}
	say(40)
	say(30) // lo que lleva en la toma nunca baja
	if c := e.queueItem(t, 1).Cap; c.Tokens != 40 || c.Over() || len(told) != 0 {
		t.Fatalf("antes del tope: %+v %v", c, told)
	}
	say(120)
	say(130)
	if len(told) != 1 || told[0].Released || told[0].Cap == nil || told[0].Cap.Tokens < 100 {
		t.Fatalf("se avisa una vez y no se quita: %+v", told)
	}
	if i := e.queueItem(t, 1); i.Holder != "uno" || !i.Cap.Over() {
		t.Fatalf("la sigue teniendo: %+v", i)
	}
	by := issues.Releaser{User: e.ana.ID, Agent: "uno", Tried: "la mitad", Remaining: "las pruebas", Tokens: 140}
	if err := e.svc.Release(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), by, "llegué al tope"); err != nil {
		t.Fatal(err)
	}
	i := e.queueItem(t, 1)
	if i.Cap.Tokens != 140 || i.Tries != 0 || !strings.Contains(i.Waiting(), "pasó su tope") {
		t.Fatalf("de relevo y pasada: %+v %q", i, i.Waiting())
	}
	if out := e.take(t, "dos"); out != nil {
		t.Fatalf("lo pasado de tope no se reparte: #%d", out.Issue.Number)
	}
	if err := e.svc.Enqueue(ctx, e.cp, 1, e.ana.ID, 0); err != nil {
		t.Fatal(err)
	}
	if out := e.take(t, "dos"); out == nil || out.Cap.MaxTokens != 100 || out.Cap.Tokens != 0 {
		t.Fatalf("vuelta a poner, cuenta nueva: %+v", out)
	}
}

// El tiempo suma entre tomas, y con take_away se le quita a quien la tenga contando un intento.
func TestQueueCapOfTimeTakesItAway(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	e.svc.Now = func() time.Time { return now }
	e.queued(t, 1)
	released := 0
	e.svc.OnQueueMove = func(_ context.Context, _ conv.Project, m issues.QueueMove) {
		if m.Kind == issues.MoveCapped && m.Released {
			released++
		}
	}
	if err := e.svc.SetQueueCap(ctx, e.cp, 1, issues.QueueCap{MaxMinutes: 60, TakeAway: true}); err != nil {
		t.Fatal(err)
	}
	if e.take(t, "uno") == nil {
		t.Fatal("no tomó")
	}
	now = now.Add(40 * time.Minute)
	by := issues.Releaser{User: e.ana.ID, Agent: "uno", Tried: "la mitad", Remaining: "las pruebas"}
	if err := e.svc.Release(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), by, "sin contexto"); err != nil {
		t.Fatal(err)
	}
	if e.take(t, "dos") == nil {
		t.Fatal("aún le quedan 20 minutos")
	}
	now = now.Add(25 * time.Minute)
	if err := e.svc.SweepQueue(ctx); err != nil {
		t.Fatal(err)
	}
	i := e.queueItem(t, 1)
	if i.Holder != "" || i.Tries != 1 || i.Cap.Minutes() != 65 || released != 1 {
		t.Fatalf("quitada: %+v, avisos %d", i, released)
	}
	if _, err := e.svc.RenewTaken(ctx, e.cp, 1, e.taker(t, "dos")); !errors.Is(err, issues.ErrNotHolder) || !strings.Contains(err.Error(), "pasó el tope") {
		t.Fatalf("quien la tenía se entera al renovar: %v", err)
	}
	attempts, err := e.svc.Attempts(ctx, e.cp, 1)
	if err != nil || len(attempts) != 2 {
		t.Fatalf("intentos: %+v %v", attempts, err)
	}
	if out := e.take(t, "tres"); out != nil {
		t.Fatalf("pasada, no se reparte: #%d", out.Issue.Number)
	}
}

// El tope de un plan lo llevan sus tareas, también las que se ponen en la cola después.
func TestQueueCapOfAPlan(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	plan, err := e.svc.CreatePlan(ctx, e.cp, conv.User(e.ana.ID, "ana"), examplePlan())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetQueueCap(ctx, e.cp, plan.Parent, issues.QueueCap{MaxTokens: 500, Plan: true}); err != nil {
		t.Fatal(err)
	}
	later := plan.Tasks[2].Number // la que el plan no puso en la cola
	if err := e.svc.Enqueue(ctx, e.cp, later, e.ana.ID, 0); err != nil {
		t.Fatal(err)
	}
	for _, task := range plan.Tasks {
		if c := e.queueItem(t, task.Number).Cap; c.MaxTokens != 500 {
			t.Fatalf("#%d sin el tope del plan: %+v", task.Number, c)
		}
	}
	if err := e.svc.SetQueueCap(ctx, e.cp, plan.Parent, issues.QueueCap{Plan: true}); err != nil {
		t.Fatal(err)
	}
	if c := e.queueItem(t, later).Cap; c.Set() {
		t.Fatalf("quitado: %+v", c)
	}
}

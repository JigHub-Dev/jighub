package issues_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// queued crea n issues de ana y los pone en la cola con prioridad normal.
func (e env) queued(t *testing.T, n int) {
	t.Helper()
	ctx := context.Background()
	for k := range n {
		i, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: fmt.Sprintf("Tarea %d", k+1)})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.svc.Enqueue(ctx, e.cp, i.Number, e.ana.ID, 0); err != nil {
			t.Fatal(err)
		}
	}
}

// taker es un agente de ana que toma con el token de ella.
func (e env) taker(t *testing.T, name string) issues.Taker {
	t.Helper()
	tk, err := e.svc.QueueTaker(context.Background(), conv.User(e.ana.ID, "ana"), e.ana.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func (e env) take(t *testing.T, name string) *issues.Taken {
	t.Helper()
	out, err := e.svc.Take(context.Background(), e.cp, e.taker(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestQueueNeverGivesTheSameIssueTwice(t *testing.T) {
	e := setup(t)
	e.queued(t, 8)
	takers := make([]issues.Taker, 16)
	for k := range takers {
		takers[k] = e.taker(t, fmt.Sprintf("agente-%d", k))
	}
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		given = map[int]string{}
	)
	for _, tk := range takers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := e.svc.Take(context.Background(), e.cp, tk)
			if errors.Is(err, issues.ErrQueueLimit) || (err == nil && out == nil) {
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if other, dup := given[out.Issue.Number]; dup {
				t.Errorf("#%d se dio a %s y a %s", out.Issue.Number, other, tk.Agent)
			}
			given[out.Issue.Number] = tk.Agent
		}()
	}
	wg.Wait()
	if len(given) != 8 {
		t.Fatalf("se repartieron %d de 8", len(given))
	}
}

func TestQueueOrderAndWhatItSkips(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	e.queued(t, 6)
	// 1 cerrado, 2 bloqueado por el 6, 3 asignado a otro, 4 con el título cambiado; 6 sube a prioridad alta.
	if err := e.svc.Close(ctx, e.cp, 1, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddBlocker(ctx, e.cp, 2, ana, 6); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AssignAgent(ctx, e.cp, 3, ana, "otro"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE issues SET title = 'Otra cosa' WHERE project_id = $1 AND number = 4", e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Enqueue(ctx, e.cp, 6, e.ana.ID, 1); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{6, 5} {
		out := e.take(t, "uno")
		if out == nil || out.Issue.Number != want {
			t.Fatalf("esperaba #%d, salió %+v", want, out)
		}
	}
	if out := e.take(t, "uno"); out != nil {
		t.Fatalf("no quedaba nada que dar: #%d", out.Issue.Number)
	}
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 5 {
		t.Fatalf("el cerrado sale de la cola: %d %v", len(items), err)
	}
}

func TestQueueLeaseLimitsAndRelease(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 5)
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	uno := e.taker(t, "uno")
	for range issues.QueuePerAgent {
		if e.take(t, "uno") == nil {
			t.Fatal("había que dar uno")
		}
	}
	if _, err := e.svc.Take(ctx, e.cp, uno); !errors.Is(err, issues.ErrQueueLimit) {
		t.Fatalf("tope por agente: %v", err)
	}
	// Otro agente no renueva ni suelta lo ajeno.
	dos := e.taker(t, "dos")
	if _, err := e.svc.RenewTaken(ctx, e.cp, 1, dos); !errors.Is(err, issues.ErrNotHolder) {
		t.Fatalf("renovar lo de otro: %v", err)
	}
	if err := e.svc.Release(ctx, e.cp, 1, dos.Actor, issues.Releaser{User: e.ana.ID, Agent: "dos", Tried: "nada"}, "no es mío"); !errors.Is(err, issues.ErrNotHolder) {
		t.Fatalf("soltar lo de otro: %v", err)
	}
	// Al soltarlo vuelve a la cola, pero no a quien lo soltó.
	if err := e.svc.Release(ctx, e.cp, 1, uno.Actor, issues.Releaser{User: e.ana.ID, Agent: "uno", Tried: "leerlo"}, "falta un dato"); err != nil {
		t.Fatal(err)
	}
	if out := e.take(t, "uno"); out == nil || out.Issue.Number != 4 {
		t.Fatalf("no se le devuelve lo que soltó: %+v", out)
	}
	if out := e.take(t, "dos"); out == nil || out.Issue.Number != 1 {
		t.Fatalf("otro sí lo recibe: %+v", out)
	}
	// Renovar cuenta el plazo desde ahora; lo no renovado caduca, pierde la asignación y vuelve.
	now = now.Add(issues.QueueLease - time.Minute)
	if _, err := e.svc.RenewTaken(ctx, e.cp, 1, dos); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := e.svc.RenewTaken(ctx, e.cp, 2, uno); !errors.Is(err, issues.ErrNotHolder) {
		t.Fatalf("caducado: %v", err)
	}
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range items {
		if (i.Number == 1) != (i.Holder == "dos") || (i.Number != 1 && i.Holder != "") {
			t.Fatalf("tras caducar: %+v", i)
		}
	}
}

func TestQueueNameOfAnotherAccount(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	leo, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		actor conv.Actor
		name  string
	}{
		{conv.User(leo.ID, "leo"), "robot"},  // el agente de otra persona
		{conv.User(leo.ID, "leo"), "ana"},    // la cuenta de otra persona
		{conv.User(e.ana.ID, "ana"), ""},     // una persona tiene que decir el nombre
		{conv.User(e.ana.ID, "ana"), "jigd"}, // el servidor no es un agente
		{conv.Actor{Kind: "agent", UserID: &e.bot.ID, Name: "robot"}, "uno"},
	} {
		if _, err := e.svc.QueueTaker(ctx, c.actor, e.ana.ID, c.name); !errors.Is(err, issues.ErrQueueAgent) {
			t.Fatalf("%q como %q: %v", c.actor.Name, c.name, err)
		}
	}
	if tk := e.taker(t, "robot"); tk.Assignee == nil || *tk.Assignee != e.bot.ID {
		t.Fatalf("el agente propio queda asignado con su cuenta: %+v", tk)
	}
}

func TestQueueSweepReturnsExpiredWithoutAnyoneLooking(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	e.queued(t, 1)
	if e.take(t, "uno") == nil {
		t.Fatal("no tomó nada")
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	held := "SELECT count(*) FROM issue_queue WHERE holder <> ''"
	assigned := "SELECT count(*) FROM issue_assignees WHERE name = 'uno'"
	if err := e.svc.SweepQueue(ctx); err != nil || count(held) != 1 || count(assigned) != 1 {
		t.Fatalf("antes del plazo no se toca: %v", err)
	}
	now = now.Add(issues.QueueLease + time.Minute)
	if err := e.svc.SweepQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if count(held) != 0 || count(assigned) != 0 {
		t.Fatal("lo caducado sigue tomado o asignado")
	}
	if err := e.svc.SweepQueue(ctx); err != nil {
		t.Fatalf("segunda pasada: %v", err)
	}
}

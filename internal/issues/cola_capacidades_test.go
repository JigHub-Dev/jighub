package issues_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"jighub/internal/issues"
)

// need vuelve a poner un issue diciendo qué pide saber.
func (e env) need(t *testing.T, number, priority int, needs ...string) {
	t.Helper()
	if err := e.svc.EnqueueAsking(context.Background(), e.cp, number, e.ana.ID, priority, issues.QueueWants{Needs: needs}); err != nil {
		t.Fatal(err)
	}
}

func (e env) takeKnowing(t *testing.T, name string, can ...string) *issues.Taken {
	t.Helper()
	tk := e.taker(t, name)
	tk.Can = can
	out, err := e.svc.Take(context.Background(), e.cp, tk)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestQueueGivesByDeclaredSkills(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 3)
	e.need(t, 2, 0, "Go", "sql")
	e.need(t, 3, 0, "css")
	// Sin declarar nada solo toca lo que no pide nada, aunque lo demás llegara antes.
	if out := e.takeKnowing(t, "uno"); out == nil || out.Issue.Number != 1 {
		t.Fatalf("sin capacidades: %+v", out)
	}
	if out := e.takeKnowing(t, "uno", "go"); out != nil {
		t.Fatalf("le falta sql: #%d", out.Issue.Number)
	}
	out := e.takeKnowing(t, "uno", "SQL", "go", "css")
	if out == nil || out.Issue.Number != 2 || !slices.Equal(out.Needs, []string{"go", "sql"}) || out.Holding != 2 || out.Limit != issues.QueuePerAgent {
		t.Fatalf("lo que más pide primero: %+v", out)
	}
	// Volver a ponerlo sin decirlo conserva lo que pedía; una lista vacía lo quita.
	if err := e.svc.Enqueue(ctx, e.cp, 3, e.ana.ID, 1); err != nil {
		t.Fatal(err)
	}
	if got := e.takeKnowing(t, "dos"); got != nil {
		t.Fatalf("sigue pidiendo css: #%d", got.Issue.Number)
	}
	e.need(t, 3, 1, []string{}...)
}

func TestQueueSkillsAndOwnLimitAreChecked(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 3)
	if err := e.svc.EnqueueAsking(ctx, e.cp, 1, e.ana.ID, 0, issues.QueueWants{Needs: []string{"dos palabras"}}); !errors.Is(err, issues.ErrQueueSkill) {
		t.Fatalf("capacidad rara: %v", err)
	}
	tk := e.taker(t, "uno")
	tk.Max = issues.QueuePerAgent + 1
	if _, err := e.svc.Take(ctx, e.cp, tk); !errors.Is(err, issues.ErrQueueMax) {
		t.Fatalf("tope imposible: %v", err)
	}
	tk.Max = 1
	if out, err := e.svc.Take(ctx, e.cp, tk); err != nil || out == nil || out.Limit != 1 {
		t.Fatalf("el primero: %+v %v", out, err)
	}
	if _, err := e.svc.Take(ctx, e.cp, tk); !errors.Is(err, issues.ErrQueueLimit) {
		t.Fatalf("su propio tope: %v", err)
	}
}

// Dos que saben lo mismo, a la vez y con un solo issue para ellos: se lo lleva uno.
func TestQueueTwoSkilledTakersAtOnce(t *testing.T) {
	e := setup(t)
	e.queued(t, 1)
	e.need(t, 1, 0, "go")
	takers := []issues.Taker{e.taker(t, "uno"), e.taker(t, "dos")}
	for k := range takers {
		takers[k].Can = []string{"go"}
	}
	got := make([]*issues.Taken, len(takers))
	var wg sync.WaitGroup
	for k, tk := range takers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := e.svc.Take(context.Background(), e.cp, tk)
			if err != nil {
				t.Error(err)
			}
			got[k] = out
		}()
	}
	wg.Wait()
	if (got[0] == nil) == (got[1] == nil) {
		t.Fatalf("uno y solo uno: %+v %+v", got[0], got[1])
	}
}

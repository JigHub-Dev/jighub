package issues_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"jighub/internal/issues"
)

func queueNumbers(t *testing.T, e env) []int {
	t.Helper()
	items, err := e.svc.Queue(context.Background(), e.cp)
	if err != nil {
		t.Fatal(err)
	}
	var out []int
	for _, i := range items {
		out = append(out, i.Number)
	}
	return out
}

func TestQueueLimitsPerProject(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if got, err := e.svc.QueueLimits(ctx, e.cp); err != nil || got != issues.DefaultQueueLimits() {
		t.Fatalf("de fábrica: %+v %v", got, err)
	}
	for name, change := range map[string]func(*issues.QueueLimits){
		"sin plazo":            func(l *issues.QueueLimits) { l.Hours = 0 },
		"más de una semana":    func(l *issues.QueueLimits) { l.Hours = issues.QueueLeaseMaxHours + 1 },
		"cero por agente":      func(l *issues.QueueLimits) { l.PerAgent = 0 },
		"cola mayor de la que": func(l *issues.QueueLimits) { l.Max = issues.QueueMax + 1 },
		"sin intentos":         func(l *issues.QueueLimits) { l.Tries = 0 },
	} {
		l := issues.DefaultQueueLimits()
		change(&l)
		if err := e.svc.SetQueueLimits(ctx, e.cp, l); !errors.Is(err, issues.ErrQueueSettings) {
			t.Errorf("%s: %v", name, err)
		}
	}
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	e.queued(t, 3)
	l := issues.DefaultQueueLimits()
	l.Hours, l.PerAgent, l.Max, l.Tries = 8, 1, 3, 1
	if err := e.svc.SetQueueLimits(ctx, e.cp, l); err != nil {
		t.Fatal(err)
	}
	out := e.take(t, "uno")
	if out == nil || out.Limit != 1 || !out.Until.Equal(now.Add(8*time.Hour)) {
		t.Fatalf("plazo y tope del proyecto: %+v", out)
	}
	if _, err := e.svc.Take(ctx, e.cp, e.taker(t, "uno")); !errors.Is(err, issues.ErrQueueLimit) {
		t.Fatalf("tope por agente: %v", err)
	}
	// Con un solo intento, al caducar espera a una persona.
	now = now.Add(9 * time.Hour)
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil {
		t.Fatal(err)
	}
	var spent int
	for _, i := range items {
		if i.Exhausted() {
			spent++
		}
	}
	if spent != 1 {
		t.Fatalf("agotados: %d de %+v", spent, items)
	}
}

func TestQueueManualOrder(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 4)
	if got := queueNumbers(t, e); !slices.Equal(got, []int{1, 2, 3, 4}) {
		t.Fatalf("por antigüedad: %v", got)
	}
	move := func(number int, to string, want []int) {
		t.Helper()
		if err := e.svc.MoveQueued(ctx, e.cp, number, to); err != nil {
			t.Fatal(err)
		}
		if got := queueNumbers(t, e); !slices.Equal(got, want) {
			t.Errorf("#%d %s: %v, quería %v", number, to, got, want)
		}
	}
	move(3, "primero", []int{3, 1, 2, 4})
	move(1, "abajo", []int{3, 2, 1, 4})
	move(4, "arriba", []int{3, 2, 4, 1})
	move(3, "arriba", []int{3, 2, 4, 1}) // en el borde no cambia nada
	if err := e.svc.MoveQueued(ctx, e.cp, 1, "lejos"); !errors.Is(err, issues.ErrQueueMove) {
		t.Errorf("sin decir adónde: %v", err)
	}
	if out := e.take(t, "uno"); out == nil || out.Issue.Number != 3 {
		t.Fatalf("sale el primero del orden puesto: %+v", out)
	}
	// Lo nuevo entra detrás de lo ordenado; cambiar de prioridad quita el puesto.
	if err := e.svc.Enqueue(ctx, e.cp, 2, e.ana.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Enqueue(ctx, e.cp, 2, e.ana.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := queueNumbers(t, e); !slices.Equal(got, []int{3, 4, 1, 2}) {
		t.Errorf("tras cambiar la prioridad de #2: %v", got)
	}
}

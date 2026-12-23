package issues_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Una cola que se vacía avisa una vez, cuando lleva un rato vacía; la que nunca tuvo tareas, y la que se vuelve a llenar y
// vaciar enseguida, no.
func TestQueueDrainedNoticeOncePerEmptying(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var offset time.Duration
	e.svc.Now = func() time.Time { return time.Now().Add(offset) }
	leo, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Maintainers = func(context.Context, uuid.UUID) ([]uuid.UUID, error) { return []uuid.UUID{leo.ID}, nil }
	var told []issues.QueueDrain
	e.svc.OnDrained = func(_ context.Context, _ conv.Project, d issues.QueueDrain) error {
		told = append(told, d)
		return nil
	}
	sweep := func(later time.Duration) {
		t.Helper()
		offset += later
		if err := e.svc.SweepQueue(ctx); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(number int) {
		t.Helper()
		if out := e.take(t, "uno"); out == nil || out.Issue.Number != number {
			t.Fatalf("tomar #%d: %+v", number, out)
		}
		if err := e.svc.Close(ctx, e.cp, number, conv.User(e.ana.ID, "ana"), issues.Resolved, 0); err != nil {
			t.Fatal(err)
		}
	}

	sweep(0)
	sweep(time.Hour)
	if len(told) != 0 {
		t.Fatalf("sin tareas nunca: %+v", told)
	}

	e.queued(t, 2)
	sweep(0)
	finish(1)
	for _, agent := range []string{"dos", "tres", "cuatro"} {
		if out := e.take(t, agent); out == nil || out.Issue.Number != 2 {
			t.Fatalf("tomar: %+v", out)
		}
		e.release(t, 2, agent, "a", "b")
	}
	sweep(0)
	if len(told) != 0 {
		t.Fatalf("recién vaciada: %+v", told)
	}
	sweep(6 * time.Minute)
	sweep(time.Minute)
	if len(told) != 1 || told[0].Done != 1 || told[0].Exhausted != 1 {
		t.Fatalf("una vez: %+v", told)
	}
	var notices int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'cola-agentes' AND subject = 'cola-sin-tareas'
		AND user_id = ANY($1::uuid[]) AND title NOT LIKE '%Tarea%'`, []uuid.UUID{leo.ID, e.ana.ID}).Scan(&notices); err != nil || notices != 2 {
		t.Fatalf("a quien mantiene y a quien las puso: %d %v", notices, err)
	}

	// Vuelve a llenarse y vaciarse en minutos: es la misma tanda.
	if err := e.svc.Enqueue(ctx, e.cp, 2, e.ana.ID, 0); err != nil {
		t.Fatal(err)
	}
	sweep(0)
	finish(2)
	sweep(0)
	sweep(6 * time.Minute)
	if len(told) != 1 {
		t.Fatalf("repetido: %+v", told)
	}
}

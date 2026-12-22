package codesearch

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// El turno pasa de dirección en dirección, cada una con una en marcha y una esperando; quien se rinde sale de la cola.
func TestVisitasPorTurnos(t *testing.T) {
	l := &line{running: map[uuid.UUID]bool{}}
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	queued := func(n int) {
		for {
			l.mu.Lock()
			have := len(l.queue)
			l.mu.Unlock()
			if have == n {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	order := make(chan uuid.UUID, 4)
	dones := make(chan func(), 4)
	ask := func(ctx context.Context, who uuid.UUID) {
		go func() {
			done, ok := l.wait(ctx, who, 1)
			if !ok {
				order <- uuid.Nil
				return
			}
			order <- who
			dones <- done
		}()
	}
	ctx := context.Background()
	first, ok := l.wait(ctx, a, 1)
	if !ok {
		t.Fatal("sin nadie, no dio turno")
	}
	ask(ctx, a) // la segunda de a, antes que b
	queued(1)
	ask(ctx, b)
	queued(2)
	if _, ok := l.wait(ctx, a, 1); ok {
		t.Fatal("una dirección tiene dos esperando")
	}
	gone, cancel := context.WithCancel(ctx)
	ask(gone, c)
	queued(3)
	cancel()
	if who := <-order; who != uuid.Nil {
		t.Fatalf("turno a quien no le tocaba: %v", who)
	}
	queued(2)
	first()
	if who := <-order; who != b {
		t.Fatal("la dirección que acaba pasó delante de otra que esperaba")
	}
	(<-dones)()
	if who := <-order; who != a {
		t.Fatal("la segunda de a no llegó a correr")
	}
	(<-dones)()
	if len(l.running) != 0 || len(l.queue) != 0 {
		t.Fatalf("quedó algo: %d en marcha, %d esperando", len(l.running), len(l.queue))
	}
}

package web

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// Con el índice muy atrasado, una página que lo pide varias veces no espera varias veces, y el trabajo sigue aunque se vaya.
func TestPuestaAlDiaNoFrenaLaPagina(t *testing.T) {
	var g catchUps
	var runs atomic.Int32
	release := make(chan struct{})
	work := func(ctx context.Context) error {
		runs.Add(1)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	const patience, limit = 300 * time.Millisecond, time.Minute

	ctx, leave := context.WithCancel(context.Background())
	start := time.Now()
	for range 5 {
		if err := g.wait(ctx, "p", patience, limit, work); !errors.Is(err, errIndexBehind) {
			t.Fatalf("con el índice atrasado, wait = %v", err)
		}
	}
	if took := time.Since(start); took >= 3*patience {
		t.Fatalf("cinco llamadas esperaron %v: la paciencia se cuenta una sola vez", took)
	}
	leave() // quien la pidió se va
	time.Sleep(100 * time.Millisecond)
	g.mu.Lock()
	c := g.m["p"]
	g.mu.Unlock()
	if c == nil {
		t.Fatal("el trabajo se cortó al irse quien lo pidió")
	}
	// La siguiente visita tampoco espera, pida la paciencia que pida: se cuenta desde que el trabajo empezó.
	if err := g.wait(context.Background(), "p", time.Minute, limit, work); !errors.Is(err, errIndexBehind) {
		t.Fatalf("la siguiente visita, wait = %v", err)
	}

	// El final se mira en la propia puesta al día: quien se uniera ahora con wait ya no la esperaría.
	close(release)
	select {
	case <-c.done:
		if c.err != nil {
			t.Fatalf("el trabajo se cortó con la petición: %v", c.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("el trabajo no terminó")
	}
	if n := runs.Load(); n != 1 {
		t.Fatalf("corrió %d veces", n)
	}
	if err := g.wait(context.Background(), "q", time.Minute, limit, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("al día, wait = %v", err)
	}
}

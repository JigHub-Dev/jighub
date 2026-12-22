package estado

import (
	"context"
	"errors"
	"testing"
	"time"

	"jighub/internal/dbtest"
)

func TestCleanDejaTextoPlano(t *testing.T) {
	if got := CleanTitle("  Caída\tdel\x00 motor\u202e \n hoy "); got != "Caída del motor hoy" {
		t.Errorf("título: %q", got)
	}
	if got := CleanBody("uno\r\n\r\n  \u200b\ndos\x07\n"); got != "uno\ndos" {
		t.Errorf("texto: %q", got)
	}
}

// Muchas visitas seguidas comprueban una sola vez; pasado el tope se vuelve a mirar.
func TestLaFotoSeRecuerda(t *testing.T) {
	var calls int
	b := New(dbtest.Pool(t), Probes{
		DB:   func(context.Context) error { calls++; return nil },
		Code: func(context.Context) error { return errors.New("dial unix /var/run/jigd.sock") },
		Jobs: func() (bool, bool) { return false, false },
	}, true)
	now := time.Now()
	b.now = func() time.Time { return now }
	for range 50 {
		b.Snapshot(context.Background())
	}
	s := b.Snapshot(context.Background())
	if calls != 1 || !s.Public || s.Unread {
		t.Fatalf("comprobaciones: %d, foto: %+v", calls, s)
	}
	if len(s.Parts) != 2 || !s.Parts[0].OK || s.Parts[1].OK {
		t.Errorf("partes (la cola sin vigilar no sale): %+v", s.Parts)
	}
	now = now.Add(ttl)
	b.Snapshot(context.Background())
	b.Invalidate()
	b.Snapshot(context.Background())
	if calls != 3 {
		t.Errorf("tras caducar e invalidar: %d comprobaciones", calls)
	}
}

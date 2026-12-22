package aviso

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/dbtest"
)

func TestCheck(t *testing.T) {
	now := time.Date(2030, 3, 1, 12, 0, 0, 0, time.UTC)
	in := now.Add(time.Hour)
	got, err := Check("  Hay corte\n\u202eel viernes ", now, in, now)
	if err != nil || got != "Hay corte el viernes" {
		t.Errorf("limpieza: %q %v", got, err)
	}
	for name, c := range map[string]struct {
		text         string
		starts, ends time.Time
	}{
		"vacío":          {" \u200b ", now, in},
		"largo":          {strings.Repeat("á", MaxText+1), now, in},
		"sin final":      {"x", now, time.Time{}},
		"al revés":       {"x", in, now.Add(time.Minute)},
		"ya pasó":        {"x", now.Add(-2 * time.Hour), now.Add(-time.Hour)},
		"duración vacía": {"x", in, in},
	} {
		if _, err := Check(c.text, c.starts, c.ends, now); err == nil {
			t.Errorf("%s: se aceptó", name)
		}
	}
	if _, err := Check(strings.Repeat("á", MaxText), now, in, now); err != nil {
		t.Errorf("justo en el tope: %v", err)
	}
}

// Se enseña solo entre inicio y fin, mirado en cada llamada, y sustituir o quitar se nota al invalidar.
func TestBoardVentana(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	b := NewBoard(pool, false)
	clock := now
	b.now = func() time.Time { return clock }
	if _, ok := b.Current(); ok {
		t.Fatal("sin nada puesto")
	}
	first, err := Put(ctx, pool, Announcement{Text: "obras", Starts: now.Add(time.Second), Ends: now.Add(5 * time.Second)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.Invalidate()
	for _, c := range []struct {
		at   time.Duration
		want bool
	}{{0, false}, {time.Second, true}, {4 * time.Second, true}, {5 * time.Second, false}} {
		clock = now.Add(c.at)
		if _, ok := b.Current(); ok != c.want {
			t.Errorf("a los %v: %v", c.at, ok)
		}
	}
	second, err := Put(ctx, pool, Announcement{Text: "otras", Starts: now, Ends: now.Add(time.Hour)}, nil)
	if err != nil || second == first {
		t.Fatalf("el nuevo lleva otro identificador: %v %v", second, err)
	}
	b.Invalidate()
	if s, ok := b.Current(); !ok || s.Text != "otras" || s.StatusLink {
		t.Errorf("sustituido: %+v %v", s, ok)
	}
	if was, err := Clear(ctx, pool); err != nil || !was {
		t.Fatalf("quitar: %v %v", was, err)
	}
	b.Invalidate()
	if _, ok := b.Current(); ok {
		t.Error("quitado y sigue")
	}
}

package tope

import (
	"testing"
	"time"
)

func TestConsumoPorVentana(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }

	c := Windowed("k", "cosas por hora", 2, []time.Time{ago(10), ago(70), ago(50)}, time.Hour, now)
	if c.Used != 2 || c.Remaining() != 0 || !c.Full() || !c.FreesAt.Equal(ago(50).Add(time.Hour)) {
		t.Fatalf("lleno: %+v", c)
	}
	// Con más de los que caben, hay sitio cuando salen todos los que sobran.
	c = Windowed("k", "x", 1, []time.Time{ago(50), ago(10)}, time.Hour, now)
	if !c.FreesAt.Equal(ago(10).Add(time.Hour)) {
		t.Fatalf("sobran: %v", c.FreesAt)
	}
	c = Windowed("k", "x", 5, []time.Time{ago(50), ago(10)}, time.Hour, now)
	if c.Remaining() != 3 || !c.FreesAt.Equal(ago(50).Add(time.Hour)) {
		t.Fatalf("con sitio: %+v", c)
	}
	c = Windowed("k", "x", 0, nil, time.Hour, now)
	if c.Full() || c.Remaining() != 0 || !c.FreesAt.IsZero() {
		t.Fatalf("sin tope y sin gasto: %+v", c)
	}
}

package ui

import (
	"context"
	"testing"
	"time"

	"jighub/internal/idioma"
)

func TestRelEnElIdiomaDeQuienMira(t *testing.T) {
	antes := Ahora
	defer func() { Ahora = antes }()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	Ahora = func() time.Time { return now }
	en := idioma.Con(context.Background(), "en")
	for _, c := range []struct {
		hace   time.Duration
		en, es string
	}{{5 * time.Minute, "5 min ago", "hace 5 min"}, {30 * time.Hour, "yesterday", "ayer"}, {72 * time.Hour, "3 days ago", "hace 3 d"}} {
		if got := RelIn(en, now.Add(-c.hace)); got != c.en {
			t.Errorf("en %v: %q", c.hace, got)
		}
		if got := Rel(now.Add(-c.hace)); got != c.es {
			t.Errorf("es %v: %q", c.hace, got)
		}
	}
}

package parte_test

import (
	"testing"
	"time"

	"jighub/internal/parte"
)

func TestPeriodo(t *testing.T) {
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	seen := now.Add(-10 * time.Hour)
	for nombre, x := range map[string]struct {
		since, hours string
		seen         time.Time
		from         time.Time
		basis        string
		clamped      bool
	}{
		"sin pedir ni marca":   {"", "", time.Time{}, now.Add(-24 * time.Hour), parte.BasisDay, false},
		"sin pedir, con marca": {"", "", seen, seen, parte.BasisSeen, false},
		"desde visto":          {"visto", "", seen, seen, parte.BasisSeen, false},
		"horas":                {"", "3", seen, now.Add(-3 * time.Hour), parte.BasisHours, false},
		"fecha del formulario": {"2026-12-21T22:30", "", seen, time.Date(2026, 12, 21, 22, 30, 0, 0, time.UTC), parte.BasisSince, false},
		"RFC 3339":             {"2026-12-22T01:00:00+01:00", "", seen, time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC), parte.BasisSince, false},
		"demasiado atrás":      {"2026-01-01T00:00", "", seen, now.Add(-parte.MaxHours * time.Hour), parte.BasisSince, true},
		"marca vieja":          {"", "", now.Add(-900 * time.Hour), now.Add(-parte.MaxHours * time.Hour), parte.BasisSeen, true},
	} {
		got, err := parte.Parse(x.since, x.hours, x.seen, now)
		if err != nil || !got.Since.Equal(x.from) || !got.Until.Equal(now) || got.Basis != x.basis || got.Clamped != x.clamped {
			t.Errorf("%s: %+v %v", nombre, got, err)
		}
	}
	for nombre, x := range map[string][2]string{
		"las dos cosas": {"visto", "3"}, "cero horas": {"", "0"}, "demasiadas": {"", "721"}, "no es número": {"", "tres"},
		"fecha futura": {"2026-12-23T00:00", ""}, "no es fecha": {"ayer", ""},
	} {
		if _, err := parte.Parse(x[0], x[1], seen, now); err == nil {
			t.Errorf("%s: aceptado", nombre)
		}
	}
}

package authz

import (
	"testing"
	"time"
)

func TestFitsDays(t *testing.T) {
	since := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	d := 24 * time.Hour
	for _, c := range []struct {
		name               string
		born, expires, now time.Time
		want               bool
	}{
		{"emitido antes de la regla vale hasta su fecha", since.Add(-d), since.Add(89 * d), since, true},
		{"dentro del tope", since.Add(d), since.Add(8 * d), since.Add(2 * d), true},
		{"el minuto de holgura de la emisión", since.Add(d), since.Add(8*d + time.Second), since.Add(2 * d), true},
		{"más largo que el tope", since.Add(d), since.Add(9 * d), since.Add(2 * d), false},
		{"permiso que se renueva, antiguo: cuenta desde la regla", since.Add(-30 * d), time.Time{}, since.Add(6 * d), true},
		{"permiso que se renueva, antiguo y pasado el plazo", since.Add(-30 * d), time.Time{}, since.Add(7 * d), false},
		{"permiso que se renueva, nuevo: cuenta desde que se aprobó", since.Add(5 * d), time.Time{}, since.Add(11 * d), true},
		{"permiso que se renueva, nuevo y pasado el plazo", since.Add(5 * d), time.Time{}, since.Add(13 * d), false},
	} {
		if got := fitsDays(c.born, c.expires, since, 7, c.now); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// «Revocar» quita el plazo de gracia a lo que no cumplía, y solo a eso.
func TestRevocarQuitaElPlazo(t *testing.T) {
	since := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	d := 24 * time.Hour
	rule := dayRule{Days: 7, Since: since, Cut: since.Add(2 * d), CutDays: 7}
	now := since.Add(3 * d)
	for _, c := range []struct {
		name          string
		born, expires time.Time
		want          bool
	}{
		{"largo y anterior", since.Add(-d), since.Add(89 * d), false},
		{"corto y anterior", since.Add(-d), since.Add(6 * d), true},
		{"aplicación aprobada hace un mes", since.Add(-30 * d), time.Time{}, false},
		{"aplicación aprobada hace poco: hasta que pasen los días", since.Add(-d), time.Time{}, true},
	} {
		if got := rule.allows(c.born, c.expires, now); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

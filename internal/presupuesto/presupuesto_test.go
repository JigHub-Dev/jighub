package presupuesto

import (
	"testing"
	"time"
)

func TestPeriodos(t *testing.T) {
	at := time.Date(2026, 12, 23, 22, 30, 0, 0, time.UTC) // miércoles
	for period, want := range map[string][2]string{
		Day:   {"2026-12-23", "2026-12-24"},
		Week:  {"2026-12-21", "2026-12-28"},
		Month: {"2026-12-01", "2027-01-01"},
	} {
		start, end := Bounds(period, at)
		if start.Format(time.DateOnly) != want[0] || end.Format(time.DateOnly) != want[1] {
			t.Errorf("%s: %s %s", period, start, end)
		}
	}
	if start, _ := Bounds(Week, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)); start.Day() != 21 {
		t.Errorf("el domingo es de la semana que empezó el lunes: %s", start)
	}
}

func TestUmbralDeAviso(t *testing.T) {
	for _, c := range []struct {
		tokens  int64
		percent int
		want    int64
	}{{1000, 80, 800}, {7, 80, 6}, {1, 80, 1}, {MaxTokens, 80, MaxTokens / 10 * 8}} {
		if got := warnAt(c.tokens, c.percent); got != c.want {
			t.Errorf("warnAt(%d, %d) = %d, quería %d", c.tokens, c.percent, got, c.want)
		}
	}
}

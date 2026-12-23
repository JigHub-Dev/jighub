package issues_test

import (
	"testing"
	"time"

	"jighub/internal/issues"
)

func TestForecast(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		open, recent int
		want         string
	}{
		{open: 0, recent: 5},
		{open: 3, recent: 0},
		{open: 1000, recent: 1},
		{open: 10, recent: 10, want: "2027-01-19"},
		{open: 1, recent: 28, want: "2026-12-23"},
		{open: 3, recent: 2, want: "2027-02-02"},
	} {
		got := ""
		if at := issues.Forecast(c.open, c.recent, now); at != nil {
			got = at.Format(time.DateOnly)
		}
		if got != c.want {
			t.Errorf("Forecast(%d, %d) = %q, quería %q", c.open, c.recent, got, c.want)
		}
	}
}

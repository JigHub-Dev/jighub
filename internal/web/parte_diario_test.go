package web

import (
	"testing"
	"time"

	"jighub/internal/parte"
	"jighub/internal/vistazo"
	"jighub/internal/webhooks"
)

// Lo viejo que sigue esperando se cuenta, pero no es algo que haya pasado; el rojo no se cuenta también como atasco.
func TestCifrasDelParteDiario(t *testing.T) {
	since := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)
	before, after := since.Add(-time.Hour), since.Add(time.Hour)
	pending := func(k vistazo.Kind, at time.Time) parte.Pending {
		return parte.Pending{Item: vistazo.Item{Kind: k, Since: at}}
	}
	old := parte.Report{Needs: []parte.Pending{pending(parte.Halted, before)}, Stuck: []parte.Pending{pending(vistazo.SaysStuck, before)}}
	if got, want := dailyCount(old, since), (webhooks.DailyFigures{Waiting: 1, Stuck: 1}); got != want {
		t.Errorf("lo viejo: %+v", got)
	}
	day := parte.Report{
		Projects: []parte.Project{{Lands: 3, Reverts: 1, Red: []parte.Red{{Open: true, Opened: after}}}},
		Stuck:    []parte.Pending{pending(vistazo.Red, after)},
	}
	if got, want := dailyCount(day, since), (webhooks.DailyFigures{Landed: 3, Reverted: 1, Red: 1, RedOpen: true, Happened: true}); got != want {
		t.Errorf("el día: %+v", got)
	}
}

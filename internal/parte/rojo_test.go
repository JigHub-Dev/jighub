package parte

import (
	"testing"
	"time"
)

func TestRedPhrases(t *testing.T) {
	at := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	r := Red{Opened: at, Closed: at.Add(72 * time.Minute), Owner: "ana", Note: "era la migración", NoteBy: "ana"}
	if r.Lasted() != "1h12m" || r.Who() != "lo llevó @ana" || r.LastNote() != "última nota, de @ana: era la migración" {
		t.Errorf("cerrado: %q %q %q", r.Lasted(), r.Who(), r.LastNote())
	}
	open := Red{Opened: at, Open: true}
	if open.Lasted() != "" || open.Who() != "nadie lo ha tomado" || open.LastNote() != "" {
		t.Errorf("abierto: %q %q %q", open.Lasted(), open.Who(), open.LastNote())
	}
}

package parte

import (
	"context"
	"testing"
	"time"

	"jighub/internal/idioma"
)

func TestRedPhrases(t *testing.T) {
	es := idioma.Con(context.Background(), "es")
	at := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	r := Red{Opened: at, Closed: at.Add(72 * time.Minute), Owner: "ana", Note: "era la migración", NoteBy: "ana"}
	if r.Lasted() != "1h12m" || r.Who(es) != "lo llevó @ana" || r.LastNote(es) != "última nota, de @ana: era la migración" {
		t.Errorf("cerrado: %q %q %q", r.Lasted(), r.Who(es), r.LastNote(es))
	}
	open := Red{Opened: at, Open: true}
	if open.Lasted() != "" || open.Who(es) != "nadie lo ha tomado" || open.LastNote(es) != "" {
		t.Errorf("abierto: %q %q %q", open.Lasted(), open.Who(es), open.LastNote(es))
	}
}

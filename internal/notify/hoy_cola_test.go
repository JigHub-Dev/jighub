package notify_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/notify"
)

func TestElCorreoDeHoyCuentaLoQueEsperaRevision(t *testing.T) {
	title, _ := notify.DayText(context.Background(), notify.DayCounts{ToReview: 3}, nil)
	if !strings.Contains(title, "3 cosas por revisar") {
		t.Fatalf("título: %q", title)
	}
	// El semanal ya nombra las revisiones pedidas: no se cuentan dos veces.
	title, _ = notify.DayText(context.Background(), notify.DayCounts{ToReview: 3, Reviews: []string{"equipo/app #4"}, Week: true}, nil)
	if strings.Contains(title, "por revisar") {
		t.Fatalf("título semanal: %q", title)
	}
}

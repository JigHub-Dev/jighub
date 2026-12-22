package tope_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"jighub/internal/tope"
)

type frenado struct{ d time.Duration }

func (f frenado) Error() string          { return "frenado" }
func (f frenado) RetryIn() time.Duration { return f.d }

func TestEsperaYVentanaDeUnTope(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "1 s", 400 * time.Millisecond: "1 s", 40 * time.Second: "40 s", time.Minute: "1 min", 61 * time.Second: "2 min",
		time.Hour: "1 h", 3*time.Hour + 5*time.Minute: "3 h 5 min",
	} {
		if got := tope.Wait(d); got != want {
			t.Errorf("Wait(%v) = %q, se esperaba %q", d, got, want)
		}
	}
	for d, want := range map[time.Duration]string{
		time.Minute: "por minuto", 5 * time.Minute: "cada 5 minutos", time.Hour: "por hora", 24 * time.Hour: "cada 24 horas",
	} {
		if got := tope.Every(d); got != want {
			t.Errorf("Every(%v) = %q, se esperaba %q", d, got, want)
		}
	}
}

func TestRetryAfterSoloEnTopesPorTiempo(t *testing.T) {
	if d := tope.RetryIn(fmt.Errorf("al escribir: %w", frenado{time.Minute})); d != time.Minute {
		t.Errorf("RetryIn = %v", d)
	}
	if d := tope.RetryIn(errors.New("otro")); d != 0 {
		t.Errorf("un error sin espera: %v", d)
	}
	h := http.Header{}
	tope.SetRetryAfter(h, 0)
	if h.Get("Retry-After") != "" {
		t.Error("un tope que no se libera solo no lleva Retry-After")
	}
	tope.SetRetryAfter(h, 60*time.Second+time.Millisecond)
	if got := h.Get("Retry-After"); got != "61" {
		t.Errorf("Retry-After = %q", got)
	}
}

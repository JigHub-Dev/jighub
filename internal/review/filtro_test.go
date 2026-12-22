package review_test

import (
	"testing"

	"jighub/internal/review"
)

func TestFiltroDeRevision(t *testing.T) {
	for _, c := range []struct {
		in, rest, value string
		found           bool
	}{
		{"caché revisión:sin-revisar -wip", "caché -wip", "sin-revisar", true},
		{"review:concerns", "", "concerns", true},
		{"is:sin-revisar login", "login", "sin-revisar", true},
		{`"revisión:ok de ayer"`, `"revisión:ok de ayer"`, "", false},
		{"is:abierta", "is:abierta", "", false},
	} {
		rest, value, found := review.SplitQuery(c.in)
		if rest != c.rest || value != c.value || found != c.found {
			t.Errorf("%q: %q %q %v", c.in, rest, value, found)
		}
	}
	for in, want := range map[string]string{"SIN": "sin-revisar", "reparos": "con-reparos", "ok": "revisado", "resueltos": "reparos-resueltos"} {
		if got, ok := review.FilterState(in); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	if _, ok := review.FilterState("quizá"); ok {
		t.Error("admitió un estado que no existe")
	}
}

package mcpsrv

import (
	"strings"
	"testing"
)

// Solo se dice con qué seguir de las clases que salieron, y cada una una vez.
func TestNextSteps(t *testing.T) {
	if got := nextSteps(nil); got != "" {
		t.Errorf("sin nada: %q", got)
	}
	if got := nextSteps([]string{"halted"}); got != "" {
		t.Errorf("sin herramienta: %q", got)
	}
	got := nextSteps([]string{"stalled", "approval", "no_signal"})
	if strings.Count(got, "\n- ") != 2 {
		t.Errorf("quería dos líneas:\n%s", got)
	}
	for _, want := range []string{"held_change", "pause_agent"} {
		if !strings.Contains(got, want) {
			t.Errorf("sin %s:\n%s", want, got)
		}
	}
}

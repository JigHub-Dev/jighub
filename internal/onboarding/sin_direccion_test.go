package onboarding

import (
	"strings"
	"testing"
)

// Sin la dirección de jig para la red, quien administra lee el ajuste que falta; los demás, a quién pedirlo.
func TestNoJigAddress(t *testing.T) {
	if got := NoJigAddress(true); !strings.Contains(got, "JIGHUB_JIGD_PUBLIC_URL") {
		t.Errorf("a quien administra no se le nombra el ajuste: %q", got)
	}
	if got := NoJigAddress(false); strings.Contains(got, "JIGHUB_") || !strings.Contains(got, "quien administra") {
		t.Errorf("a los demás: %q", got)
	}
}

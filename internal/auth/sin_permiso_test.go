package auth_test

import (
	"strings"
	"testing"

	"jighub/internal/auth"
)

// A quien se le niega la entrada se le dice qué hacer, también con otra cuenta.
func TestLasEntradasRechazadasDicenQueHacer(t *testing.T) {
	for err, want := range map[error][]string{
		auth.ErrAccountDisabled: {"desactivada", "quien administra", "otra cuenta"},
		auth.ErrSignupClosed:    {"invitación", "si ya tienes cuenta aquí"},
	} {
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%q no dice %q", err, w)
			}
		}
	}
}

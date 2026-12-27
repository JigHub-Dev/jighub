package proposals

import (
	"strings"
	"testing"
)

func TestResolverUnChoqueDiceDeDondeSacarElOriginalSinRol(t *testing.T) {
	got := PullResolve(7)
	for _, want := range []string{"«Crudo»", "con un rol allí", "…/archivo/@7/"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en: %s", want, got)
		}
	}
}

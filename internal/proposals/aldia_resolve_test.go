package proposals

import (
	"strings"
	"testing"
)

func TestResolverUnChoqueDiceQueSeMarqueElOriginalAlEntrar(t *testing.T) {
	got := PullResolve(7)
	for _, want := range []string{"«jig login»", "marcaste ese proyecto", "@7"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en: %s", want, got)
		}
	}
}

package mcpsrv

import (
	"context"
	"strings"
	"testing"
)

func TestRojoDiceComoRecuperarSinJig(t *testing.T) {
	var seen []string
	s := restoSession(`{"enabled":true,"red":true,"tip":12,"suspects":[{"tx":9}],"reverts":[{"tx":9,"revert_tx":10,"recover":"jig reapply @9"}]}`, &seen)
	out, err := s.whyRed(context.Background(), whyRedInput{Project: "a/b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Con jig: jig reapply @9", "(con @10)", "revert_changes con el @N de la reversión", "get_review con change"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}

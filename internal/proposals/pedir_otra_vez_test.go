package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
)

func TestSeVuelveAPedirLoQueQuedoAtras(t *testing.T) {
	changes := proposals.Verdict{Verdict: proposals.VerdictChanges, Version: 1}
	approve := proposals.Verdict{Verdict: proposals.VerdictApprove, Version: 1}
	var keeps, drops proposals.ReviewState
	drops.DismissOnPush = true

	for _, c := range []struct {
		name string
		st   proposals.ReviewState
		v    proposals.Verdict
		rev  int
		want bool
	}{
		{"cambios pedidos y versión nueva", keeps, changes, 2, true},
		{"cambios pedidos sobre la de ahora", keeps, changes, 1, false},
		{"visto bueno que cayó", drops, approve, 2, true},
		{"visto bueno que sigue contando", keeps, approve, 2, false},
		{"visto bueno de la de ahora", drops, approve, 1, false},
		{"solo un comentario", drops, proposals.Verdict{Verdict: proposals.VerdictComment, Version: 1}, 2, false},
	} {
		if got := c.st.AskAgain(c.v, c.rev); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

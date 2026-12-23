package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/proposals"
)

func TestFaltanVistosBuenos(t *testing.T) {
	st := proposals.ReviewState{ReviewSettings: proposals.ReviewSettings{Required: true, MinApprovals: 2}, Approvals: 1}
	if why := st.Missing(false); !strings.Contains(why, "1 de 2") {
		t.Fatalf("con uno de dos: %q", why)
	}
	st.Approvals = 2
	if why := st.Missing(false); why != "" {
		t.Fatalf("con los dos: %q", why)
	}
	// Sin «pedir visto bueno», el número no cuenta.
	st = proposals.ReviewState{ReviewSettings: proposals.ReviewSettings{MinApprovals: 3}}
	if st.Need() != 0 || st.Missing(false) != "" {
		t.Fatalf("sin exigir: %d %q", st.Need(), st.Missing(false))
	}
}

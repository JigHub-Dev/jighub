package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/proposals"
)

func TestStringConservaQuienPropuso(t *testing.T) {
	for in, want := range map[string]string{"is:persona": "is:persona", "is:humano": "is:persona", "is:agente": "is:agente"} {
		q := proposals.ParseQuery(in)
		if got := q.String(); !strings.Contains(got, want) || proposals.ParseQuery(got).AuthorKind != q.AuthorKind || q.AuthorKind == "" {
			t.Errorf("%q: %q, quería %q", in, got, want)
		}
	}
}

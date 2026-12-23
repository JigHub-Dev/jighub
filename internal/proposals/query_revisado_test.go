package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
)

func TestBuscarPorQuienRevisó(t *testing.T) {
	for _, in := range []string{"revisado-por:@ana", "reviewed-by:ana"} {
		q := proposals.ParseQuery(in)
		if q.ReviewedBy != "ana" || q.Text != "" {
			t.Fatalf("%s: %+v", in, q)
		}
		if got := q.String(); got != "revisado-por:ana" {
			t.Errorf("forma canónica: %q", got)
		}
	}
}

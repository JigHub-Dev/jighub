package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
)

func TestBuscarPorRevisorYQuienParticipa(t *testing.T) {
	q := proposals.ParseQuery(`review-requested:@yo commenter:ana involves:luis -label:"no se hará"`)
	if q.Reviewer != "yo" || q.Commenter != "ana" || q.Involves != "luis" || len(q.NotLabels) != 1 || q.NotLabels[0] != "no se hará" || q.Text != "" {
		t.Fatalf("%+v", q)
	}
	if got := proposals.ParseQuery(q.String()).String(); got != q.String() {
		t.Errorf("no vuelve igual: %q != %q", got, q.String())
	}
}

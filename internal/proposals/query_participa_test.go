package proposals_test

import (
	"strings"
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

// `asignado:` se lee y se vuelve a escribir; sin:responsable es asignado:ninguno.
func TestQueryAsignado(t *testing.T) {
	if q := proposals.ParseQuery("asignado:@ana"); q.Assignee != "ana" || !strings.Contains(q.String(), "asignado:ana") {
		t.Errorf("asignado: %+v %q", q, q.String())
	}
	if q := proposals.ParseQuery("sin:responsable"); q.Assignee != "ninguno" {
		t.Errorf("sin:responsable: %+v", q)
	}
	if q := proposals.ParseQuery("asignado:"); q.Assignee != "" || q.Text != "asignado:" {
		t.Errorf("sin valor queda como texto: %+v", q)
	}
}

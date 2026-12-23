package porrevisar

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// En «todo lo que espera» manda el tiempo, no el motivo; lo que no tiene fecha va al final y dos cosas distintas de un mismo
// proyecto no se funden.
func TestByAge(t *testing.T) {
	p := uuid.New()
	day := func(n int) time.Time { return time.Date(2026, 12, n, 0, 0, 0, 0, time.UTC) }
	q := byAge([]Item{
		{Kind: KindApproval, Project: p, Approval: "A1", Since: day(20)},
		{Kind: KindScript, Project: p, ID: "desplegar"},
		{Kind: KindQuestion, Project: p, ID: "q1", Since: day(3)},
		{Kind: KindAsked, Project: p, Number: 4, Since: day(9)},
		{Kind: KindTries, Project: p, Number: 4, ID: "cola 4", Since: day(1)},
		{Kind: KindBrake, ID: "pausa bot", Since: day(5)},
	}, false)
	var got []string
	for _, it := range q.Items {
		got = append(got, it.Kind)
	}
	want := []string{KindTries, KindQuestion, KindBrake, KindAsked, KindApproval, KindScript}
	if len(got) != len(want) {
		t.Fatalf("filas: %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("orden: %v", got)
		}
	}
}

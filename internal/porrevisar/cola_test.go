package porrevisar_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/porrevisar"
)

func TestOrderPorUrgenciaYEspera(t *testing.T) {
	p := uuid.New()
	day := func(n int) time.Time { return time.Date(2026, 12, n, 0, 0, 0, 0, time.UTC) }
	q := porrevisar.Order([]porrevisar.Item{
		{Kind: porrevisar.KindFree, Project: p, Number: 1, Since: day(1)},
		{Kind: porrevisar.KindAsked, Project: p, Number: 2, Since: day(5), AskedBy: "beto"},
		{Kind: porrevisar.KindChange, Project: p, Tx: 9, Since: day(1)},
		{Kind: porrevisar.KindAsked, Project: p, Number: 3, Since: day(2)},
		{Kind: porrevisar.KindVeto, Project: p, Number: 2, Since: day(6), SeenRev: 1},
		{Kind: porrevisar.KindApproval, Project: p, Approval: "A3", Since: day(20)},
		{Kind: porrevisar.KindApproval, Project: p, Approval: "A3", Trunk: "v1", Since: day(21)},
	}, false)
	var got []string
	for _, it := range q.Items {
		got = append(got, it.Kind)
	}
	want := []string{porrevisar.KindApproval, porrevisar.KindApproval, porrevisar.KindVeto, porrevisar.KindAsked, porrevisar.KindChange, porrevisar.KindFree}
	if len(got) != len(want) {
		t.Fatalf("filas: %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("orden: %v", got)
		}
	}
	// La #2 sale una vez, como lo que más urge, sin perder quién la pidió.
	if it := q.Items[2]; it.Number != 2 || it.AskedBy != "beto" || it.SeenRev != 1 {
		t.Fatalf("la repetida: %+v", it)
	}
	if q.Counts[porrevisar.KindApproval] != 2 || q.Counts[porrevisar.KindAsked] != 1 {
		t.Fatalf("cuentas: %v", q.Counts)
	}
	if only := q.Only(porrevisar.KindAsked); len(only.Items) != 1 || only.Items[0].Number != 3 || len(q.Items) != 6 {
		t.Fatalf("Only: %+v", only.Items)
	}
}

func TestOrderCortaYLoDice(t *testing.T) {
	var items []porrevisar.Item
	for i := range porrevisar.Max + 1 {
		items = append(items, porrevisar.Item{Kind: porrevisar.KindFree, Project: uuid.Nil, Number: i + 1})
	}
	q := porrevisar.Order(items, false)
	if len(q.Items) != porrevisar.Max || !q.Truncated {
		t.Fatalf("%d %v", len(q.Items), q.Truncated)
	}
}

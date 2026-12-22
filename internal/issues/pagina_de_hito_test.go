package issues

import (
	"slices"
	"testing"
	"time"
)

func TestMoveNumber(t *testing.T) {
	base := []int32{1, 2, 3, 4}
	for _, c := range []struct {
		n    int32
		move string
		want []int32
	}{
		{3, MoveUp, []int32{1, 3, 2, 4}},
		{1, MoveUp, []int32{1, 2, 3, 4}},
		{2, MoveDown, []int32{1, 3, 2, 4}},
		{4, MoveDown, []int32{1, 2, 3, 4}},
		{4, MoveFirst, []int32{4, 1, 2, 3}},
		{1, MoveLast, []int32{2, 3, 4, 1}},
	} {
		got, found, err := moveNumber(base, c.n, c.move)
		if err != nil || !found || !slices.Equal(got, c.want) {
			t.Errorf("mover %d %s: %v %v %v, quería %v", c.n, c.move, got, found, err, c.want)
		}
	}
	if !slices.Equal(base, []int32{1, 2, 3, 4}) {
		t.Fatalf("el orden de entrada no se toca: %v", base)
	}
	if _, found, _ := moveNumber(base, 9, MoveUp); found {
		t.Error("una issue que no está no se mueve")
	}
	if _, _, err := moveNumber(base, 1, "lejos"); err != ErrMilestoneMove {
		t.Errorf("movimiento desconocido: %v", err)
	}
}

func TestChartPoints(t *testing.T) {
	until := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	got := chartPoints([]dayCount{{"2026-03-01", 2}, {"2026-03-03", 1}}, []dayCount{{"2026-03-02", 1}, {"2026-03-05", 1}}, until)
	var totals, closed []int
	for _, p := range got {
		totals, closed = append(totals, p.Total), append(closed, p.Closed)
	}
	if !slices.Equal(totals, []int{0, 2, 2, 3, 3, 3}) || !slices.Equal(closed, []int{0, 0, 1, 1, 1, 2}) {
		t.Fatalf("acumulados: %v %v", totals, closed)
	}
	long := chartPoints([]dayCount{{"2020-01-01", 3}}, []dayCount{{"2025-06-01", 3}}, until)
	if len(long) != MaxChartPoints {
		t.Fatalf("puntos: %d", len(long))
	}
	last := long[len(long)-1]
	if long[0].Total != 0 || last.Total != 3 || last.Closed != 3 || last.Day.Format(time.DateOnly) != "2026-03-05" {
		t.Fatalf("extremos: %+v %+v", long[0], last)
	}
	if chartPoints(nil, nil, until) != nil {
		t.Fatal("sin issues no hay gráfica")
	}
}

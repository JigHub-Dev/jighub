package boards_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/boards"
	"jighub/internal/issues"
)

// La fecha de un ítem es la del campo de fecha; si no, la de su iteración; si no, la del hito. «Espera a» marca lo que no cabe,
// y los hitos cuentan solo los ítems dados.
func TestBuildSchedule(t *testing.T) {
	project := uuid.New()
	iter := boards.Field{ID: uuid.New(), Kind: boards.KindIteration, Iterations: []boards.Iteration{{ID: uuid.New(), Title: "Iteración 1", Start: day(2027, 1, 4), Days: 14}}}
	date := boards.Field{ID: uuid.New(), Kind: boards.KindDate}
	mile := uuid.New()
	item := func(n int, values map[uuid.UUID]boards.Value) boards.Item {
		return boards.Item{ID: uuid.New(), ProjectID: project, ProjectSlug: "acuario", Number: n, State: "open", Values: values}
	}
	inIter := item(1, map[uuid.UUID]boards.Value{iter.ID: {IterationID: iter.Iterations[0].ID}})
	dated := item(2, map[uuid.UUID]boards.Value{iter.ID: {IterationID: iter.Iterations[0].ID}, date.ID: {Date: day(2027, 2, 10)}})
	byMile := item(3, nil)
	byMile.MilestoneID, byMile.MilestoneDue, byMile.Milestone = mile, day(2027, 3, 1), "v1"
	closed := item(4, nil)
	closed.State, closed.MilestoneID, closed.MilestoneDue, closed.Milestone = "closed", mile, day(2027, 3, 1), "v1"
	closed.Blockers = []int{1}
	none := item(5, nil)
	// #1 espera a #2 (acaba después), a #9 (que no está en el tablero) y a #3.
	inIter.Blockers = []int{9, 2, 3}
	all := []boards.Item{inIter, dated, byMile, closed, none}

	s := boards.BuildSchedule(all, all, &iter, nil, &date, day(2027, 2, 1))
	var order []int
	for _, sl := range s.Dated {
		order = append(order, sl.Item.Number)
	}
	if !slices.Equal(order, []int{1, 2, 3, 4}) || len(s.Undated) != 1 || s.Undated[0].Item.Number != 5 {
		t.Fatalf("orden %v, sin fecha %+v", order, s.Undated)
	}
	first := s.Dated[0]
	if first.From != boards.FromIteration || !first.Start.Equal(day(2027, 1, 4)) || !first.End.Equal(day(2027, 1, 17)) || !first.Late || !first.Mark.IsZero() {
		t.Fatalf("por iteración: %+v", first)
	}
	if len(first.Waits) != 3 || !first.Waits[0].After || first.Waits[0].Number != 2 || !first.Waits[1].After || first.Waits[2].After || first.Waits[2].Number != 9 || !first.Waits[2].End.IsZero() {
		t.Fatalf("espera: %+v", first.Waits)
	}
	if got := s.Dated[1]; got.From != boards.FromDate || !got.End.Equal(day(2027, 2, 10)) || !got.Start.Equal(day(2027, 1, 4)) || got.Late {
		t.Fatalf("por fecha: %+v", got)
	}
	if got := s.Dated[2]; got.From != boards.FromMilestone || !got.Mark.Equal(day(2027, 3, 1)) {
		t.Fatalf("por hito: %+v", got)
	}
	if got := s.Dated[3]; len(got.Waits) != 0 || got.Late {
		t.Fatalf("un cerrado no espera ni está vencido: %+v", got)
	}
	if len(s.Milestones) != 1 || s.Milestones[0].Total != 2 || s.Milestones[0].Closed != 1 || s.Milestones[0].Late {
		t.Fatalf("hitos: %+v", s.Milestones)
	}
	// Con el filtro, los hitos y el avance salen solo de lo que se muestra; la fecha de lo que se espera, de lo que se puede leer.
	s = boards.BuildSchedule(all, []boards.Item{inIter}, &iter, nil, &date, day(2027, 2, 1))
	if len(s.Milestones) != 0 || !s.Dated[0].Waits[0].After {
		t.Fatalf("filtrado: %+v", s)
	}

	// Al cortar se van primero los cerrados que ya pasaron, y después los del final.
	old := item(6, map[uuid.UUID]boards.Value{date.ID: {Date: day(2026, 1, 1)}})
	old.State = "closed"
	all = []boards.Item{old, inIter, dated, byMile}
	sch := boards.BuildSchedule(all, all, &iter, nil, &date, day(2027, 2, 1))
	cut := boards.TrimSlots(sch.Dated, 3, day(2027, 2, 1))
	if len(cut) != 3 || cut[0].Item.Number != 1 {
		t.Fatalf("corte: %+v", cut)
	}
	if cut = boards.TrimSlots(sch.Dated, 2, day(2027, 2, 1)); len(cut) != 2 || cut[1].Item.Number != 2 {
		t.Fatalf("corte a dos: %+v", cut)
	}
}

// Con inicio propio la barra va del inicio al fin; sin fin no vence ni cuenta para «acaba después»; cruzado, no se dibuja.
func TestBuildScheduleStart(t *testing.T) {
	project := uuid.New()
	start := boards.Field{ID: uuid.New(), Kind: boards.KindDate}
	end := boards.Field{ID: uuid.New(), Kind: boards.KindDate}
	item := func(n int, from, to time.Time) boards.Item {
		v := map[uuid.UUID]boards.Value{}
		if !from.IsZero() {
			v[start.ID] = boards.Value{Date: from}
		}
		if !to.IsZero() {
			v[end.ID] = boards.Value{Date: to}
		}
		return boards.Item{ID: uuid.New(), ProjectID: project, Number: n, State: "open", Values: v}
	}
	both := item(1, day(2027, 3, 1), day(2027, 3, 20))
	open := item(2, day(2027, 1, 1), time.Time{})
	crossed := item(3, day(2027, 4, 1), day(2027, 3, 25))
	both.Blockers = []int{2}
	all := []boards.Item{both, open, crossed}

	s := boards.BuildSchedule(all, all, nil, &start, &end, day(2027, 2, 1))
	if len(s.Dated) != 3 || len(s.Undated) != 0 {
		t.Fatalf("con fecha: %+v", s)
	}
	if got := s.Dated[0]; got.Item.Number != 2 || got.From != boards.FromStart || got.Late || !got.Mark.Equal(day(2027, 1, 1)) {
		t.Fatalf("solo inicio: %+v", got)
	}
	if got := s.Dated[1]; got.Item.Number != 1 || !got.BarStart.Equal(day(2027, 3, 1)) || !got.BarEnd.Equal(day(2027, 3, 20)) || !got.Mark.IsZero() || got.Waits[0].After {
		t.Fatalf("inicio y fin: %+v", got)
	}
	if got := s.Dated[2]; !got.Inverted || !got.BarStart.IsZero() || !got.Start.Equal(day(2027, 3, 25)) || !got.OwnStart.Equal(day(2027, 4, 1)) {
		t.Fatalf("cruzado: %+v", got)
	}
	// Sin elegir campo de inicio, todo como antes.
	s = boards.BuildSchedule(all, all, nil, nil, &end, day(2027, 2, 1))
	if len(s.Undated) != 1 || !s.Dated[0].BarStart.IsZero() || !s.Dated[0].OwnStart.IsZero() {
		t.Fatalf("sin inicio: %+v", s)
	}
}

// Un ítem con iteración y fecha lleva la barra y el punto en su fila.
func TestBuildTimelineItems(t *testing.T) {
	tl := boards.BuildTimeline(boards.TimelineInput{Today: day(2025, 1, 1), Items: []boards.TLItem{
		{Title: "a", Note: "espera a #2", BarStart: day(2027, 1, 4), BarEnd: day(2027, 1, 17), Mark: day(2027, 1, 12)},
		{Title: "b", Mark: day(2027, 1, 25)},
	}})
	if len(tl.Items) != 2 || tl.Empty() || len(tl.Weeks) != 4 || tl.Items[0].Note != "espera a #2" {
		t.Fatalf("filas: %+v", tl)
	}
	var both, bars int
	for _, c := range tl.Items[0].Cells {
		if c.Bar {
			bars += c.Span
		}
		if c.Bar && c.Mark {
			both++
		}
	}
	if bars != 2 || both != 1 {
		t.Fatalf("barra y punto: %+v", tl.Items[0].Cells)
	}
	for _, c := range tl.Items[1].Cells {
		if c.Bar {
			t.Fatalf("un punto suelto no tiene barra: %+v", tl.Items[1].Cells)
		}
	}
}

// Load trae el hito con su fecha y solo los bloqueadores abiertos; de un proyecto que no se lee no llega nada.
func TestLoadScheduleData(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b, done := e.issue(t, e.cp, "Uno"), e.issue(t, e.cp, "Dos"), e.issue(t, e.cp, "Hecho")
	secret, other := e.issue(t, e.cp2, "Secreto"), e.issue(t, e.cp2, "Otro secreto")
	for _, pair := range [][2]int{{a.Number, b.Number}, {a.Number, done.Number}} {
		if err := e.iss.AddBlocker(ctx, e.cp, pair[0], e.actor, pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.iss.AddBlocker(ctx, e.cp2, secret.Number, e.actor, other.Number); err != nil {
		t.Fatal(err)
	}
	if err := e.iss.Close(ctx, e.cp, done.Number, e.actor, "resolved", 0); err != nil {
		t.Fatal(err)
	}
	m, err := e.iss.CreateMilestone(ctx, e.cp2, e.actor, issues.MilestoneInput{Title: "Oculto", Due: "2031-07-09"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.iss.SetMilestone(ctx, e.cp2, secret.Number, e.actor, &m.ID); err != nil {
		t.Fatal(err)
	}
	e.add(t, e.p1, a.Number)
	e.add(t, e.p2, secret.Number)
	d, err := e.svc.Load(ctx, e.board, func(id uuid.UUID) bool { return id == e.p1.ID })
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 1 || !slices.Equal(d.Items[0].Blockers, []int{b.Number}) {
		t.Fatalf("bloqueadores: %+v", d.Items)
	}
	if s := boards.BuildSchedule(d.Items, d.Items, nil, nil, nil, day(2027, 1, 1)); len(s.Milestones) != 0 || len(s.Dated) != 0 {
		t.Fatalf("nada del proyecto que no se lee: %+v", s)
	}
}

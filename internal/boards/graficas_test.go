package boards_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/boards"
	"jighub/internal/issues"
)

func chartDay(d int) time.Time { return time.Date(2027, 1, d, 0, 0, 0, 0, time.UTC) }

// El reparto por persona va por nombre (no por cantidad), cuenta un ítem en cada asignado y deja «Sin asignar» al final.
func TestBreakdownPeople(t *testing.T) {
	d := &boards.Data{}
	person := func(names ...string) []issues.Assignee {
		var out []issues.Assignee
		for _, n := range names {
			out = append(out, issues.Assignee{Name: n, Kind: "user"})
		}
		return out
	}
	items := []boards.Item{
		{State: "open", Assignees: person("zoe")},
		{State: "closed", Assignees: person("zoe", "Ana")},
		{State: "open", Assignees: []issues.Assignee{{Name: "bot", Kind: "agent"}}},
		{Draft: true},
	}
	got, ok := d.Breakdown(boards.ByAssignee, items)
	if !ok || got.Total != 4 || got.Closed != 1 {
		t.Fatalf("totales: %v %+v", ok, got)
	}
	want := []boards.Bar{{Label: "Ana", Closed: 1}, {Label: "bot (agente)", Open: 1}, {Label: "zoe", Open: 1, Closed: 1}, {Label: "Sin asignar", Open: 1}}
	if fmt.Sprint(got.Rows) != fmt.Sprint(want) {
		t.Fatalf("filas: %v", got.Rows)
	}
	if _, ok := d.Breakdown("nada", items); ok {
		t.Fatal("una dimensión que no existe")
	}
}

// Los grupos que pasan del tope se juntan en «Otros» sin perder ninguna cifra.
func TestBreakdownCap(t *testing.T) {
	var items []boards.Item
	for i := range boards.MaxChartRows + 5 {
		items = append(items, boards.Item{State: "open", ProjectSlug: fmt.Sprintf("p%02d", i)})
	}
	got, _ := (&boards.Data{}).Breakdown(boards.ByProject, items)
	if len(got.Rows) != boards.MaxChartRows+1 || got.Folded != 5 {
		t.Fatalf("filas %d, juntadas %d", len(got.Rows), got.Folded)
	}
	if last := got.Rows[len(got.Rows)-1]; last.Label != "Otros" || last.Open != 5 {
		t.Fatalf("Otros: %+v", last)
	}
}

// Hechos frente a total por iteración y día a día: lo cerrado antes de empezar cuenta desde el primer día, lo de después va
// aparte y no hay días del futuro.
func TestIterationsAndBurnup(t *testing.T) {
	a := boards.Iteration{ID: uuid.New(), Title: "Iteración 1", Start: chartDay(4), Days: 7}
	b := boards.Iteration{ID: uuid.New(), Title: "Iteración 2", Start: chartDay(11), Days: 7}
	f := boards.Field{ID: uuid.New(), Kind: boards.KindIteration, Iterations: []boards.Iteration{b, a}}
	tallies := []boards.Tally{
		{Iteration: a.ID, Closed: true, ClosedOn: chartDay(1), N: 1},
		{Iteration: a.ID, Closed: true, ClosedOn: chartDay(5), N: 2},
		{Iteration: a.ID, Closed: true, ClosedOn: chartDay(20), N: 1},
		{Iteration: a.ID, N: 3},
		{Iteration: b.ID, N: 1},
	}
	rows, omitted := boards.IterationsProgress(f, tallies, chartDay(6))
	if omitted != 0 || len(rows) != 2 || rows[0].Title != "Iteración 1" || !rows[0].Current || rows[0].Total != 7 || rows[0].Closed != 4 || rows[1].Total != 1 || rows[1].Closed != 0 {
		t.Fatalf("avance: %d %+v", omitted, rows)
	}
	it, ok := boards.PickIteration(f, "", chartDay(6))
	if !ok || it.ID != a.ID {
		t.Fatalf("la de hoy: %v %v", ok, it)
	}
	burn := boards.BurnupOf(it, tallies, chartDay(6))
	if burn.Total != 7 || burn.After != 1 || len(burn.Days) != 3 || burn.Days[0].Done != 1 || burn.Days[1].Done != 3 || burn.Days[2].Done != 3 {
		t.Fatalf("día a día: %+v", burn)
	}
	if future := boards.BurnupOf(b, tallies, chartDay(6)); len(future.Days) != 0 || future.Total != 1 {
		t.Fatalf("una iteración que no empezó: %+v", future)
	}
	if it, _ := boards.PickIteration(f, b.ID.String(), chartDay(6)); it.ID != b.ID {
		t.Fatalf("la pedida: %v", it)
	}
}

func TestIterationsCap(t *testing.T) {
	f := boards.Field{Kind: boards.KindIteration}
	for i := range 40 {
		f.Iterations = append(f.Iterations, boards.Iteration{ID: uuid.New(), Title: fmt.Sprintf("I%d", i), Start: chartDay(1).AddDate(0, 0, 7*i), Days: 7})
	}
	rows, omitted := boards.IterationsProgress(f, nil, chartDay(1).AddDate(0, 0, 7*30))
	if len(rows) != boards.MaxChartIterations || omitted != 40-boards.MaxChartIterations || rows[len(rows)-1].Title != "I34" {
		t.Fatalf("tope: %d %d %s", len(rows), omitted, rows[len(rows)-1].Title)
	}
}

// Los archivados cerrados cuentan en el avance, pero solo los de los proyectos que se pueden leer.
func TestArchivedTallies(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	f, err := e.svc.AddField(ctx, e.board, boards.FieldInput{Name: "Sprint", Kind: boards.KindIteration, IterStart: chartDay(4), IterDays: 7, IterCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		n       int
		project int
	}{{1, 1}, {2, 2}} {
		p, row := e.cp, e.p1
		if c.project == 2 {
			p, row = e.cp2, e.p2
		}
		i := e.issue(t, p, fmt.Sprintf("Hecho %d", c.n))
		id := e.add(t, row, i.Number)
		if err := e.svc.SetValue(ctx, e.board, id, f.ID, f.Iterations[0].Title, "ana"); err != nil {
			t.Fatal(err)
		}
		if err := e.iss.Close(ctx, p, i.Number, e.actor, issues.Resolved, 0); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.Archive(ctx, e.board, row.ID, i.Number); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.svc.ArchivedTallies(ctx, e.board, f.ID, func(id uuid.UUID) bool { return id == e.p1.ID }, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].N != 1 || !got[0].Closed || got[0].Iteration != f.Iterations[0].ID || got[0].ClosedOn.IsZero() {
		t.Fatalf("archivados: %+v", got)
	}
	if none, err := e.svc.ArchivedTallies(ctx, e.board, f.ID, nil, uuid.Nil); err != nil || len(none) != 0 {
		t.Fatalf("sin permisos: %v %+v", err, none)
	}
}

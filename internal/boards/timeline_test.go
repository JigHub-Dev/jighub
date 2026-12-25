package boards_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/boards"
	"jighub/internal/issues"
)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func spans(cells []boards.TLCell) (total, today int) {
	for _, c := range cells {
		total += c.Span
		if c.Today {
			today++
		}
	}
	return total, today
}

// La rejilla empieza en lunes, cada fila suma tantas semanas como columnas y la columna de hoy es una celda aparte en todas.
func TestBuildTimeline(t *testing.T) {
	in := boards.TimelineInput{
		Spans: []boards.TLSpan{
			{Title: "Iteración 2", Start: day(2027, 1, 18), End: day(2027, 1, 31), Total: 4, Closed: 1},
			{Title: "Iteración 1", Start: day(2027, 1, 4), End: day(2027, 1, 17), Current: true, Total: 2, Closed: 1},
		},
		Marks: []boards.TLPoint{{Title: "acuario#3 Entrega", Date: day(2027, 2, 10)}},
		Today: day(2027, 1, 6),
	}
	tl := boards.BuildTimeline(in)
	if tl.Scale != boards.ScaleWeeks || !tl.From.Equal(day(2027, 1, 4)) || len(tl.Weeks) != 6 || !tl.TodayIn {
		t.Fatalf("rejilla = %+v", tl)
	}
	if !tl.Weeks[0].Today || tl.Weeks[0].Label != "4" || tl.Weeks[1].Label != "11" || tl.Weeks[1].Today {
		t.Fatalf("semanas = %+v", tl.Weeks)
	}
	if len(tl.Months) != 2 || tl.Months[0].Label != "ene 2027" || tl.Months[0].Span != 4 || tl.Months[1].Label != "feb" || tl.Months[1].Span != 2 {
		t.Fatalf("meses = %+v", tl.Months)
	}
	if len(tl.Rows) != 2 || tl.Rows[0].Title != "Iteración 1" || !tl.Rows[0].Current {
		t.Fatalf("las iteraciones salen por fecha de inicio: %+v", tl.Rows)
	}
	for _, r := range append(append([]boards.TLRow(nil), tl.Rows...), tl.Marks...) {
		if n, today := spans(r.Cells); n != 6 || today != 1 {
			t.Fatalf("%s: %d semanas y %d columnas de hoy: %+v", r.Title, n, today, r.Cells)
		}
	}
	// Iteración 1 son las semanas 0 y 1: la de hoy (0) va aparte y la barra lleva su avance en un trozo.
	bars, text := 0, ""
	for _, c := range tl.Rows[0].Cells {
		if c.Bar {
			bars += c.Span
			if !c.Current {
				t.Fatal("la barra de la iteración en curso lo dice")
			}
			if c.Text != "" {
				text = c.Text
			}
		}
	}
	if bars != 2 || text != "50%" {
		t.Fatalf("barra de la iteración 1: %d semanas, texto %q, celdas %+v", bars, text, tl.Rows[0].Cells)
	}
	// Iteración 2 son las semanas 2 y 3, en una sola celda de dos.
	var bar boards.TLCell
	for _, c := range tl.Rows[1].Cells {
		if c.Bar {
			bar = c
		}
	}
	if bar.Span != 2 || bar.Text != "25%" || bar.Current {
		t.Fatalf("barra de la iteración 2 = %+v", bar)
	}
	// El hito cae en la semana del 8 de febrero (la 5).
	if len(tl.Marks) != 1 {
		t.Fatalf("hitos = %+v", tl.Marks)
	}
	col := 0
	for _, c := range tl.Marks[0].Cells {
		if c.Mark {
			if col != 5 || c.Span != 1 {
				t.Fatalf("la marca está en la columna %d (span %d)", col, c.Span)
			}
		}
		col += c.Span
	}
}

func TestBuildTimelineMonthsScaleAndToday(t *testing.T) {
	in := boards.TimelineInput{
		Spans: []boards.TLSpan{{Title: "I1", Start: day(2027, 1, 4), End: day(2027, 1, 17)}},
		Scale: boards.ScaleMonths,
		Today: day(2025, 6, 1), // muy lejos del rango: no se dibuja
	}
	tl := boards.BuildTimeline(in)
	if tl.Scale != boards.ScaleMonths || tl.TodayIn {
		t.Fatalf("escala %q, hoy dentro %v", tl.Scale, tl.TodayIn)
	}
	for _, w := range tl.Weeks {
		if w.Label != "" || w.Today {
			t.Fatalf("la escala por meses no rotula semanas: %+v", tl.Weeks)
		}
	}
	if len(tl.Weeks) != 2 {
		t.Fatalf("semanas = %d", len(tl.Weeks))
	}
	if boards.BuildTimeline(boards.TimelineInput{Scale: "años"}).Scale != boards.ScaleWeeks {
		t.Fatal("una escala desconocida cae en semanas")
	}
	if !boards.BuildTimeline(boards.TimelineInput{Today: day(2027, 1, 1)}).Empty() {
		t.Fatal("sin iteraciones ni hitos no hay nada que dibujar")
	}
	if !boards.ValidScale("") || !boards.ValidScale("months") || boards.ValidScale("días") {
		t.Fatal("ValidScale")
	}
}

// Una ventana de más de dos años se recorta y lo que queda fuera se cuenta; los hitos de más se cortan en MaxMarks.
func TestBuildTimelineWindow(t *testing.T) {
	in := boards.TimelineInput{
		Spans: []boards.TLSpan{
			{Title: "cerca", Start: day(2027, 1, 4), End: day(2027, 1, 17)},
			{Title: "lejos", Start: day(2030, 1, 7), End: day(2030, 1, 20)},
		},
		Today: day(2027, 1, 6),
	}
	tl := boards.BuildTimeline(in)
	if len(tl.Weeks) != boards.MaxWeeks || tl.Outside != 1 || len(tl.Rows) != 1 || tl.Rows[0].Title != "cerca" {
		t.Fatalf("ventana: %d semanas, %d fuera, filas %+v", len(tl.Weeks), tl.Outside, tl.Rows)
	}
	var marks []boards.TLPoint
	for i := 0; i < boards.MaxMarks+5; i++ {
		marks = append(marks, boards.TLPoint{Title: "h", Date: day(2027, 1, 4).AddDate(0, 0, i)})
	}
	tl = boards.BuildTimeline(boards.TimelineInput{Marks: marks, Today: day(2027, 1, 4)})
	if len(tl.Marks) != boards.MaxMarks || tl.Cut != 5 {
		t.Fatalf("hitos: %d y %d cortados", len(tl.Marks), tl.Cut)
	}
}

// «asignado:yo» y «asignado:@actual» se leen como quien mira; la caja de filtro conserva lo que se escribió.
func TestFilterMe(t *testing.T) {
	d := &boards.Data{}
	today := day(2027, 1, 4)
	mine := boards.Item{ID: uuid.New(), State: "open", Title: "mío", Assignees: []issues.Assignee{{Name: "ana"}}}
	other := boards.Item{ID: uuid.New(), State: "open", Title: "de otro", Assignees: []issues.Assignee{{Name: "beto"}}}
	nobody := boards.Item{ID: uuid.New(), State: "open", Title: "sin dueño"}
	for _, q := range []string{"asignado:yo", "asignado:@actual", "asignado:me"} {
		f := boards.ParseFilter(q, nil)
		r := f.ResolveMe("ana")
		if !r.Match(d, mine, today) || r.Match(d, other, today) || r.Match(d, nobody, today) {
			t.Errorf("%q como ana", q)
		}
		anon := f.ResolveMe("")
		if anon.Match(d, mine, today) || anon.Match(d, other, today) || anon.Match(d, nobody, today) {
			t.Errorf("%q sin sesión no encuentra nada", q)
		}
	}
	if s := boards.ParseFilter("asignado:yo is:open", nil).String(); s != "is:open asignado:yo" && s != "asignado:yo is:open" {
		t.Fatalf("la caja conserva lo escrito: %q", s)
	}
	// Un nombre que no es «yo» no se toca.
	if f := boards.ParseFilter("asignado:beto", nil).ResolveMe("ana"); !f.Match(d, other, today) || f.Match(d, mine, today) {
		t.Fatal("asignado:beto sigue siendo beto")
	}
	// «Mis ítems» manda sobre cualquier asignado que hubiera.
	m := boards.ParseFilter("asignado:beto", nil).Mine("ana")
	if !m.Match(d, mine, today) || m.Match(d, other, today) {
		t.Fatal("Mine")
	}
	if boards.ParseFilter("", nil).Mine("").Match(d, nobody, today) {
		t.Fatal("Mine sin sesión no encuentra nada")
	}
}

// Agrupar por asignado: un ítem con dos asignados sale en los dos grupos y cada grupo trae su carga.
func TestGroupByAssigneeLoad(t *testing.T) {
	pts := boards.Field{ID: uuid.New(), Name: "Puntos", Kind: boards.KindNumber}
	other := boards.Field{ID: uuid.New(), Name: "Otro", Kind: boards.KindNumber}
	d := &boards.Data{Fields: []boards.Field{other, pts}}
	val := func(n float64) map[uuid.UUID]boards.Value {
		return map[uuid.UUID]boards.Value{pts.ID: {Kind: boards.KindNumber, Number: n}}
	}
	ana, beto := issues.Assignee{Name: "ana"}, issues.Assignee{Name: "Beto"}
	items := []boards.Item{
		{ID: uuid.New(), State: "open", Title: "a", Assignees: []issues.Assignee{ana}, Values: val(3)},
		{ID: uuid.New(), State: "open", Title: "b", Assignees: []issues.Assignee{ana, beto}, Values: val(5)},
		{ID: uuid.New(), State: "open", Title: "c", Assignees: []issues.Assignee{ana}},
		{ID: uuid.New(), State: "closed", Title: "d", Assignees: []issues.Assignee{ana}, Values: val(8)},
		{ID: uuid.New(), State: "open", Title: "e", Values: val(1)},
	}
	if f, ok := d.EffortField(); !ok || f.ID != pts.ID {
		t.Fatalf("el campo de esfuerzo es «Puntos»: %+v", f)
	}
	gs := d.GroupBy(items, boards.ColAssignees)
	if len(gs) != 3 || gs[0].Title != "ana" || gs[1].Title != "Beto" || gs[2].Key != "" {
		t.Fatalf("grupos = %+v", gs)
	}
	a := gs[0].Load
	if len(gs[0].Items) != 4 || a == nil || a.Open != 3 || a.Closed != 1 || a.Effort != 8 || a.Unestimated != 1 || a.EffortName != "Puntos" {
		t.Fatalf("carga de ana = %+v (%d ítems)", a, len(gs[0].Items))
	}
	if b := gs[1].Load; len(gs[1].Items) != 1 || b.Open != 1 || b.Effort != 5 {
		t.Fatalf("carga de Beto = %+v", b)
	}
	if n := gs[2].Load; n.Open != 1 || n.Effort != 1 {
		t.Fatalf("carga sin asignar = %+v", n)
	}
	// Otro tipo de agrupación no calcula carga.
	for _, g := range d.GroupBy(items, boards.ColStatus) {
		if g.Load != nil {
			t.Fatal("solo el agrupar por asignado trae carga")
		}
	}
	// Sin campo numérico no hay esfuerzo que sumar.
	d2 := &boards.Data{}
	if g := d2.GroupBy(items[:1], boards.ColAssignees); g[0].Load.EffortName != "" || g[0].Load.Open != 1 {
		t.Fatalf("sin campo numérico: %+v", g[0].Load)
	}
}

// Por tandas, los grupos cuentan lo de todos sus ítems y las filas crecen sin perder ni repetir ninguno.
func TestGroupPageByAssignee(t *testing.T) {
	d := &boards.Data{}
	items := make([]boards.Item, 7)
	for i := range items {
		who := "ana"
		if i >= 4 {
			who = "beto"
		}
		items[i] = boards.Item{ID: uuid.New(), State: "open", Assignees: []issues.Assignee{{Name: who}}}
	}
	for limit := 1; limit <= len(items); limit++ {
		gs := d.GroupPage(items, boards.ColAssignees, limit)
		if len(gs) != 2 || gs[0].Load.Open != 4 || gs[1].Load.Open != 3 || len(gs[0].All) != 4 || len(gs[1].All) != 3 {
			t.Fatalf("con %d filas la carga es la de todos: %+v", limit, gs)
		}
		var got []uuid.UUID
		for _, g := range gs {
			for _, it := range g.Items {
				got = append(got, it.ID)
			}
		}
		if len(got) != limit {
			t.Fatalf("con tope %d salen %d filas", limit, len(got))
		}
		for i, id := range got {
			if id != items[i].ID {
				t.Fatalf("con tope %d, la fila %d no es la que toca", limit, i)
			}
		}
	}
}

// linkAt es lo que de las flechas hay en la columna col de una fila: solo lo dice la celda que empieza ahí o la que la abarca.
func linkAt(r boards.TLRow, col int) boards.LinkMask {
	at := 0
	for _, c := range r.Cells {
		if col < at+c.Span {
			return c.Link
		}
		at += c.Span
	}
	return 0
}

// La flecha sale del final de la fila que bloquea, baja (o sube) por la semana en que empieza la que espera y la apunta.
func TestBuildTimelineLinks(t *testing.T) {
	a := boards.TLItem{Key: "a", BarStart: day(2027, 1, 4), BarEnd: day(2027, 1, 10)}
	mid := boards.TLItem{Key: "m", Mark: day(2027, 1, 12)}
	b := boards.TLItem{Key: "b", BarStart: day(2027, 1, 18), BarEnd: day(2027, 1, 24), Waits: []boards.TLWait{{Key: "a"}, {Key: "no está"}}}
	tl := boards.BuildTimeline(boards.TimelineInput{Today: day(2025, 1, 1), Items: []boards.TLItem{a, mid, b}})
	if tl.Links != 1 || tl.Clashing != 0 || tl.LinksCut != 0 {
		t.Fatalf("flechas: %+v", tl)
	}
	from, through, to := tl.Items[0], tl.Items[1], tl.Items[2]
	if !linkAt(from, 1).Run() || linkAt(from, 2).Vertical() != "abajo" || linkAt(from, 2).Run() {
		t.Fatalf("salida: %+v", from.Cells)
	}
	if linkAt(through, 2).Vertical() != "entera" || linkAt(through, 1) != 0 {
		t.Fatalf("paso: %+v", through.Cells)
	}
	if m := linkAt(to, 2); m.Vertical() != "arriba" || !m.Arrow() || m.DashV() {
		t.Fatalf("punta: %+v", to.Cells)
	}

	// Contradicha y hacia arriba: lo que bloquea está debajo y acaba después de que empiece la otra.
	waiting := boards.TLItem{Key: "b", BarStart: day(2027, 1, 4), BarEnd: day(2027, 1, 24), Waits: []boards.TLWait{{Key: "a", Conflict: true}}}
	blocker := boards.TLItem{Key: "a", BarStart: day(2027, 1, 18), BarEnd: day(2027, 1, 31)}
	tl = boards.BuildTimeline(boards.TimelineInput{Today: day(2025, 1, 1), Items: []boards.TLItem{waiting, blocker}})
	if tl.Links != 1 || tl.Clashing != 1 {
		t.Fatalf("contradicha: %+v", tl)
	}
	if m := linkAt(tl.Items[0], 0); m.Vertical() != "abajo" || !m.Arrow() || !m.DashV() {
		t.Fatalf("punta hacia arriba: %+v", tl.Items[0].Cells)
	}
	for col := 0; col < 4; col++ {
		if m := linkAt(tl.Items[1], col); !m.Run() || !m.DashH() {
			t.Fatalf("tramo hacia atrás en %d: %+v", col, tl.Items[1].Cells)
		}
	}
	if linkAt(tl.Items[1], 0).Vertical() != "arriba" {
		t.Fatalf("salida hacia arriba: %+v", tl.Items[1].Cells)
	}

	// El tope: las que pasan de MaxLinks se cuentan y no se dibujan.
	many := []boards.TLItem{a}
	for i := 0; i < boards.MaxLinks+3; i++ {
		many = append(many, boards.TLItem{Key: strconv.Itoa(i), Mark: day(2027, 1, 25), Waits: []boards.TLWait{{Key: "a"}}})
	}
	tl = boards.BuildTimeline(boards.TimelineInput{Today: day(2025, 1, 1), Items: many})
	if tl.Links != boards.MaxLinks || tl.LinksCut != 3 {
		t.Fatalf("tope: %d y %d", tl.Links, tl.LinksCut)
	}
}

// Con inicio propio, empezar antes de que acabe lo que se espera también contradice la dependencia, aunque acabe a tiempo.
func TestBuildScheduleStartsBefore(t *testing.T) {
	project := uuid.New()
	start := boards.Field{ID: uuid.New(), Kind: boards.KindDate}
	end := boards.Field{ID: uuid.New(), Kind: boards.KindDate}
	blocker := boards.Item{ID: uuid.New(), ProjectID: project, Number: 1, State: "open", Values: map[uuid.UUID]boards.Value{end.ID: {Date: day(2027, 3, 10)}}}
	waiting := boards.Item{ID: uuid.New(), ProjectID: project, Number: 2, State: "open", Blockers: []int{1},
		Values: map[uuid.UUID]boards.Value{start.ID: {Date: day(2027, 3, 1)}, end.ID: {Date: day(2027, 3, 20)}}}
	all := []boards.Item{blocker, waiting}
	s := boards.BuildSchedule(all, all, nil, &start, &end, day(2027, 2, 1))
	got := s.Dated[1]
	if w := got.Waits[0]; w.After || !w.Before || !got.Clashes() {
		t.Fatalf("empieza antes: %+v", got.Waits)
	}
	// Sin campo de inicio no hay inicio que contradecir.
	if s = boards.BuildSchedule(all, all, nil, nil, &end, day(2027, 2, 1)); s.Dated[1].Clashes() {
		t.Fatalf("sin inicio: %+v", s.Dated[1].Waits)
	}
}

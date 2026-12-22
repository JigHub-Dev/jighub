package boards

import (
	"sort"
	"strconv"
	"time"
)

// Línea de tiempo del cronograma.
//
// La geometría se calcula aquí, sin base de datos, y la plantilla solo la pinta como una tabla: una columna por semana, las
// iteraciones como celdas que abarcan sus semanas (`colspan`) y los hitos como una marca en la semana de su fecha. Se hace con
// una tabla y no con estilos en línea porque la política de seguridad del sitio no los admite (style-src 'self').

// Escalas de la línea de tiempo: la misma rejilla de semanas, con columnas anchas y su fecha, o estrechas agrupadas por mes.
const (
	ScaleWeeks  = "weeks"
	ScaleMonths = "months"
)

// Límites: una ventana de más de MaxWeeks semanas se recorta, los hitos de la línea se cortan en MaxMarks y las flechas de
// dependencia en MaxLinks (lo que no se dibuja sigue en la lista).
const (
	MaxWeeks = 104
	MaxMarks = 60
	MaxLinks = 40
)

// LinkMask son los trozos de flecha de dependencia que pasan por una celda. La flecha sale del final de la fila que bloquea,
// va en horizontal hasta la semana en que empieza la que espera, baja o sube por su borde izquierdo y la apunta.
type LinkMask uint8

const (
	linkTop    LinkMask = 1 << iota // vertical en la mitad de arriba del borde izquierdo
	linkBottom                      // y en la de abajo
	linkRun                         // horizontal a lo ancho de la celda
	linkArrow                       // punta en el borde izquierdo
	linkDashV                       // el vertical es de una dependencia que las fechas contradicen
	linkDashH                       // y el horizontal

	linkEdge = linkTop | linkBottom | linkArrow // lo que va en el borde: esa columna no se funde con sus vecinas
)

// Vertical dice qué parte del borde izquierdo lleva línea: "", "entera", "arriba" o "abajo".
func (m LinkMask) Vertical() string {
	switch m & (linkTop | linkBottom) {
	case linkTop | linkBottom:
		return "entera"
	case linkTop:
		return "arriba"
	case linkBottom:
		return "abajo"
	}
	return ""
}

func (m LinkMask) Run() bool   { return m&linkRun != 0 }
func (m LinkMask) Arrow() bool { return m&linkArrow != 0 }
func (m LinkMask) DashV() bool { return m&linkDashV != 0 }
func (m LinkMask) DashH() bool { return m&linkDashH != 0 }

// ValidScale dice si la escala es una de las conocidas (vacía vale: se usa semanas).
func ValidScale(s string) bool { return s == "" || s == ScaleWeeks || s == ScaleMonths }

// TLSpan es una iteración que va como barra.
type TLSpan struct {
	Title      string
	Start, End time.Time // fechas de calendario; End es el último día
	Current    bool
	Total      int
	Closed     int
}

// TLPoint es un ítem con fecha que va como marca.
type TLPoint struct {
	Title string
	Date  time.Time
}

// TLItem es un ítem en su fila: una barra (su iteración), un punto (su fecha) o las dos cosas.
type TLItem struct {
	// Key identifica la fila para las flechas (vacía en un borrador); Waits son las de las que depende.
	Key              string
	Waits            []TLWait
	Title            string
	Note             string // lo que se avisa bajo el título: «espera a #3», «vencido»
	BarStart, BarEnd time.Time
	Mark             time.Time
}

// TLWait es una dependencia de una fila: la clave de la que la bloquea y si las fechas la contradicen.
type TLWait struct {
	Key      string
	Conflict bool
}

// TimelineInput es lo que se dibuja. Marks son los hitos; Items van en el orden dado.
type TimelineInput struct {
	Spans []TLSpan
	Marks []TLPoint
	Items []TLItem
	Scale string
	Today time.Time
}

// TLHead es un mes de la cabecera: su nombre y cuántas semanas abarca.
type TLHead struct {
	Label string
	Span  int
}

// TLWeek es una columna: la fecha del lunes (vacía en la escala por meses) y si es la de hoy.
type TLWeek struct {
	Label string
	Today bool
}

// TLCell es una celda de una fila: hueco, barra o marca. Span es cuántas semanas ocupa.
type TLCell struct {
	Span    int
	Bar     bool
	Mark    bool
	Today   bool // la columna de hoy: lleva un borde para verla aunque la celda esté vacía
	Current bool // barra de la iteración en curso
	Text    string
	Link    LinkMask
}

// TLRow es una fila: lo que dice a la izquierda y sus celdas.
type TLRow struct {
	Title      string
	Note       string
	Start, End time.Time // End vacío en un punto suelto
	Due        time.Time // fecha suelta de un ítem que además tiene barra
	Current    bool
	Cells      []TLCell
}

// Timeline es la rejilla lista para pintar. Sin filas, no hay nada que dibujar.
type Timeline struct {
	Scale    string
	From     time.Time // el lunes de la primera semana
	Weeks    []TLWeek
	Months   []TLHead
	Rows     []TLRow // iteraciones
	Marks    []TLRow // hitos
	Items    []TLRow
	TodayIn  bool // hoy cae dentro de la rejilla
	Outside  int  // filas que quedan fuera de la ventana
	Cut      int  // hitos que no caben en la línea (siguen en la lista)
	Links    int  // flechas dibujadas
	Clashing int  // de ellas, las que las fechas contradicen (van discontinuas)
	LinksCut int  // flechas que pasan del tope (las dependencias siguen en la lista)
}

// Empty dice si no hay nada que dibujar.
func (t Timeline) Empty() bool { return len(t.Rows) == 0 && len(t.Marks) == 0 && len(t.Items) == 0 }

var monthNames = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}

func dayOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// mondayOf es el lunes de la semana del día dado.
func mondayOf(t time.Time) time.Time {
	d := dayOf(t)
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

func daysBetween(a, b time.Time) int { return int(dayOf(b).Sub(dayOf(a)).Hours() / 24) }

// BuildTimeline calcula la rejilla. Las semanas empiezan en lunes.
func BuildTimeline(in TimelineInput) Timeline {
	tl := Timeline{Scale: in.Scale}
	if tl.Scale != ScaleMonths {
		tl.Scale = ScaleWeeks
	}
	var lo, hi time.Time
	grow := func(a, b time.Time) {
		a, b = dayOf(a), dayOf(b)
		if lo.IsZero() || a.Before(lo) {
			lo = a
		}
		if hi.IsZero() || b.After(hi) {
			hi = b
		}
	}
	for _, s := range in.Spans {
		grow(s.Start, s.End)
	}
	for _, m := range in.Marks {
		grow(m.Date, m.Date)
	}
	for _, it := range in.Items {
		if !it.BarStart.IsZero() {
			grow(it.BarStart, it.BarEnd)
		}
		if !it.Mark.IsZero() {
			grow(it.Mark, it.Mark)
		}
	}
	if lo.IsZero() {
		return tl
	}
	today := dayOf(in.Today)
	if !today.Before(lo.AddDate(0, 0, -42)) && !today.After(hi.AddDate(0, 0, 42)) {
		grow(today, today)
	}
	from := mondayOf(lo)
	last := mondayOf(hi)
	weeks := daysBetween(from, last)/7 + 1
	if weeks > MaxWeeks {
		// Una ventana de MaxWeeks semanas que incluya hoy si hoy cae en el rango, con ocho semanas de pasado.
		if !today.Before(from) && !today.After(last.AddDate(0, 0, 6)) {
			if start := mondayOf(today).AddDate(0, 0, -7*8); start.After(from) {
				from = start
			}
		}
		weeks = daysBetween(from, last)/7 + 1
		if weeks > MaxWeeks {
			weeks = MaxWeeks
		}
	}
	tl.From = from
	col := func(d time.Time) int {
		n := daysBetween(from, d)
		if n < 0 {
			return -1 - (-n-1)/7 // antes de la ventana: negativo
		}
		return n / 7
	}
	todayIdx := -1
	if c := col(today); c >= 0 && c < weeks {
		todayIdx = c
		tl.TodayIn = true
	}

	for i := 0; i < weeks; i++ {
		m := from.AddDate(0, 0, 7*i)
		w := TLWeek{Today: i == todayIdx}
		if tl.Scale == ScaleWeeks {
			w.Label = strconv.Itoa(m.Day())
		}
		tl.Weeks = append(tl.Weeks, w)
		first := len(tl.Months) == 0
		if !first {
			prev := from.AddDate(0, 0, 7*(i-1))
			if prev.Month() == m.Month() && prev.Year() == m.Year() {
				tl.Months[len(tl.Months)-1].Span++
				continue
			}
		}
		label := monthNames[m.Month()-1]
		if first || m.Month() == time.January {
			label += " " + strconv.Itoa(m.Year())
		}
		tl.Months = append(tl.Months, TLHead{Label: label, Span: 1})
	}

	spans := append([]TLSpan(nil), in.Spans...)
	sort.SliceStable(spans, func(a, b int) bool { return spans[a].Start.Before(spans[b].Start) })
	for _, s := range spans {
		a, b := col(s.Start), col(s.End)
		if b < 0 || a >= weeks {
			tl.Outside++
			continue
		}
		if a < 0 {
			a = 0
		}
		if b >= weeks {
			b = weeks - 1
		}
		text := ""
		if s.Total > 0 {
			text = strconv.Itoa(s.Closed*100/s.Total) + "%"
		}
		tl.Rows = append(tl.Rows, TLRow{Title: s.Title, Start: s.Start, End: s.End, Current: s.Current,
			Cells: rowCells(weeks, todayIdx, a, b, -1, s.Current, text, nil)})
	}

	marks := append([]TLPoint(nil), in.Marks...)
	sort.SliceStable(marks, func(a, b int) bool {
		if !marks[a].Date.Equal(marks[b].Date) {
			return marks[a].Date.Before(marks[b].Date)
		}
		return marks[a].Title < marks[b].Title
	})
	for _, m := range marks {
		c := col(m.Date)
		if c < 0 || c >= weeks {
			tl.Outside++
			continue
		}
		if len(tl.Marks) >= MaxMarks {
			tl.Cut++
			continue
		}
		tl.Marks = append(tl.Marks, TLRow{Title: m.Title, Start: m.Date, Cells: rowCells(weeks, todayIdx, noBar, -1, c, false, "", nil)})
	}
	var drawn []itemSpan
	for _, it := range in.Items {
		from, to, mark := noBar, -1, -1
		row := TLRow{Title: it.Title, Note: it.Note, Start: it.Mark}
		if !it.BarStart.IsZero() {
			row.Start, row.End, row.Due = it.BarStart, it.BarEnd, it.Mark
			if a, b := col(it.BarStart), col(it.BarEnd); b >= 0 && a < weeks {
				from, to = max(a, 0), min(b, weeks-1)
			}
		}
		if !it.Mark.IsZero() {
			if c := col(it.Mark); c >= 0 && c < weeks {
				mark = c
			}
		}
		if to < 0 && mark < 0 {
			tl.Outside++
			continue
		}
		tl.Items = append(tl.Items, row)
		sp := itemSpan{item: it, from: from, to: to, mark: mark, first: mark, last: mark}
		if to >= from {
			sp.first = from
		}
		if mark < 0 {
			sp.last = to
		}
		drawn = append(drawn, sp)
	}
	masks := tl.linkItems(drawn, weeks)
	for i, sp := range drawn {
		tl.Items[i].Cells = rowCells(weeks, todayIdx, sp.from, sp.to, sp.mark, false, "", masks[i])
	}
	return tl
}

// itemSpan es una fila de ítem ya colocada en la rejilla: first y last son las columnas donde empieza y acaba.
type itemSpan struct {
	item           TLItem
	from, to, mark int
	first, last    int
}

// linkItems reparte las flechas de dependencia entre las filas: solo las que tienen los dos extremos en la línea, primero las
// que las fechas contradicen y como mucho MaxLinks. Devuelve, por fila, lo que pasa por cada columna (nil si nada).
func (t *Timeline) linkItems(rows []itemSpan, weeks int) [][]LinkMask {
	masks := make([][]LinkMask, len(rows))
	rowOf := map[string]int{}
	for i, r := range rows {
		if r.item.Key != "" {
			rowOf[r.item.Key] = i
		}
	}
	type link struct {
		blocker, waiting int
		conflict         bool
	}
	var links []link
	for i, r := range rows {
		for _, w := range r.item.Waits {
			if b, ok := rowOf[w.Key]; ok && b != i {
				links = append(links, link{b, i, w.Conflict})
			}
		}
	}
	sort.SliceStable(links, func(a, b int) bool { return links[a].conflict && !links[b].conflict })
	if len(links) > MaxLinks {
		t.LinksCut = len(links) - MaxLinks
		links = links[:MaxLinks]
	}
	add := func(row, col int, m LinkMask) {
		if masks[row] == nil {
			masks[row] = make([]LinkMask, weeks)
		}
		masks[row][col] |= m
	}
	for _, l := range links {
		t.Links++
		var dashV, dashH LinkMask
		if l.conflict {
			t.Clashing++
			dashV, dashH = linkDashV, linkDashH
		}
		x, end := rows[l.waiting].first, rows[l.blocker].last
		leave, arrive, step := linkBottom, linkTop, 1
		if l.waiting < l.blocker {
			leave, arrive, step = linkTop, linkBottom, -1
		}
		// El tramo horizontal: hacia delante desde donde acaba la que bloquea, o hacia atrás si acaba después de que empiece la otra.
		lo, hi := end+1, x-1
		if x <= end {
			lo, hi = x, end
		}
		for c := lo; c <= hi; c++ {
			add(l.blocker, c, linkRun|dashH)
		}
		add(l.blocker, x, leave|dashV)
		for row := l.blocker + step; row != l.waiting; row += step {
			add(row, x, linkTop|linkBottom|dashV)
		}
		add(l.waiting, x, arrive|linkArrow|dashV)
	}
	return masks
}

// noBar es el principio de una fila sin barra (con fin -1).
const noBar = 0

// rowCells reparte las semanas de una fila en celdas: hueco, barra (de from a to; ninguna si to < from), punto (en la semana
// mark; ninguno si es -1) o las dos cosas. La columna de hoy siempre es una celda aparte para que se vea marcada en todas las
// filas. El texto (el avance) va en el trozo más ancho de una barra de dos semanas o más. links, si no es nil, es lo que de las
// flechas pasa por cada columna.
func rowCells(weeks, todayIdx, from, to, mark int, current bool, text string, links []LinkMask) []TLCell {
	kind := func(i int) (k int) {
		if i >= from && i <= to {
			k = 1
		}
		if i == mark {
			k |= 2
		}
		return k
	}
	var out []TLCell
	for i := 0; i < weeks; i++ {
		k := kind(i)
		var link LinkMask
		if links != nil {
			link = links[i]
		}
		if n := len(out); n > 0 && i != todayIdx && i != todayIdx+1 && cellKind(out[n-1]) == k && out[n-1].Link == link && link&linkEdge == 0 {
			out[n-1].Span++
			continue
		}
		out = append(out, TLCell{Span: 1, Bar: k&1 != 0, Mark: k&2 != 0, Current: k&1 != 0 && current, Today: i == todayIdx, Link: link})
	}
	if text != "" && to > from {
		// El texto va en el trozo más ancho de la barra (el primero si hay empate); una barra de una sola semana no lleva texto.
		best := -1
		for i := range out {
			if out[i].Bar && (best < 0 || out[i].Span > out[best].Span) {
				best = i
			}
		}
		if best >= 0 {
			out[best].Text = text
		}
	}
	return out
}

func cellKind(c TLCell) (k int) {
	if c.Bar {
		k = 1
	}
	if c.Mark {
		k |= 2
	}
	return k
}

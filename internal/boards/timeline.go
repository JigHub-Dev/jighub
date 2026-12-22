package boards

import (
	"sort"
	"strconv"
	"time"
)

// Línea de tiempo de la hoja de ruta.
//
// La geometría se calcula aquí, sin base de datos, y la plantilla solo la pinta como una tabla: una columna por semana, las
// iteraciones como celdas que abarcan sus semanas (`colspan`) y los hitos como una marca en la semana de su fecha. Se hace con
// una tabla y no con estilos en línea porque la política de seguridad del sitio no los admite (style-src 'self').

// Escalas de la línea de tiempo: la misma rejilla de semanas, con columnas anchas y su fecha, o estrechas agrupadas por mes.
const (
	ScaleWeeks  = "weeks"
	ScaleMonths = "months"
)

// Límites: una ventana de más de MaxWeeks semanas se recorta y los hitos de la línea se cortan en MaxMarks (los demás siguen en la lista).
const (
	MaxWeeks = 104
	MaxMarks = 60
)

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

// TimelineInput es lo que se dibuja.
type TimelineInput struct {
	Spans []TLSpan
	Marks []TLPoint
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
}

// TLRow es una fila: lo que dice a la izquierda y sus celdas.
type TLRow struct {
	Title      string
	Start, End time.Time // End vacío en un hito
	Current    bool
	Cells      []TLCell
}

// Timeline es la rejilla lista para pintar. Sin filas, no hay nada que dibujar.
type Timeline struct {
	Scale   string
	From    time.Time // el lunes de la primera semana
	Weeks   []TLWeek
	Months  []TLHead
	Rows    []TLRow // iteraciones
	Marks   []TLRow // hitos
	TodayIn bool    // hoy cae dentro de la rejilla
	Outside int     // iteraciones e hitos que quedan fuera de la ventana
	Cut     int     // hitos que no caben en la línea (siguen en la lista)
}

// Empty dice si no hay nada que dibujar.
func (t Timeline) Empty() bool { return len(t.Rows) == 0 && len(t.Marks) == 0 }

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
			Cells: rowCells(weeks, todayIdx, a, b, false, s.Current, text)})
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
		tl.Marks = append(tl.Marks, TLRow{Title: m.Title, Start: m.Date, Cells: rowCells(weeks, todayIdx, c, c, true, false, "")})
	}
	return tl
}

// rowCells reparte las semanas de una fila en celdas: hueco, barra (o marca) y hueco. La columna de hoy siempre es una celda
// aparte para que se vea marcada en todas las filas. El texto (el avance) va en el trozo más ancho de una barra de dos semanas o más.
func rowCells(weeks, todayIdx, from, to int, mark, current bool, text string) []TLCell {
	kind := func(i int) int {
		if i >= from && i <= to {
			if mark {
				return 2
			}
			return 1
		}
		return 0
	}
	var out []TLCell
	for i := 0; i < weeks; i++ {
		k := kind(i)
		if n := len(out); n > 0 && i != todayIdx && i != todayIdx+1 && cellKind(out[n-1]) == k {
			out[n-1].Span++
			continue
		}
		out = append(out, TLCell{Span: 1, Bar: k == 1, Mark: k == 2, Current: k == 1 && current, Today: i == todayIdx})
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

func cellKind(c TLCell) int {
	switch {
	case c.Bar:
		return 1
	case c.Mark:
		return 2
	}
	return 0
}

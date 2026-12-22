package boards

import (
	"slices"
	"time"

	"github.com/google/uuid"
)

// Cronograma de un tablero (docs/diseno/CRONOGRAMA.md): cuándo cae cada ítem, los hitos de sus issues y a qué espera.
// No guarda nada: sale de los campos de fecha y de la iteración del ítem, de la fecha del hito de su issue y de sus dependencias.
// Todo se calcula sobre los ítems que recibe, que son los que quien mira puede leer (Load): no hay nada de los ocultos.

// De dónde sale la fecha de un ítem.
const (
	FromDate      = "date"
	FromIteration = "iteration"
	FromMilestone = "milestone"
	FromStart     = "start" // solo tiene inicio: se coloca ese día y nunca vence
)

// Topes del cronograma: hitos que se pintan y dependencias que se nombran en un ítem.
const (
	MaxMilestones = MaxMarks
	MaxWaits      = 5
)

// Slot es un ítem colocado en el tiempo. Sin fecha, End es cero. Si solo tiene inicio, End es ese día y From es FromStart.
type Slot struct {
	Item  Item
	Start time.Time // su inicio propio o el primer día de su iteración; si no tiene, End
	End   time.Time // el día en que debe estar
	From  string    // de dónde sale End
	// Iteración del ítem, barra (la iteración, o del inicio propio al fin) y fecha suelta (campo de fecha o hito, el punto).
	// Cero si no hay.
	Iteration          string
	IterStart, IterEnd time.Time
	BarStart, BarEnd   time.Time
	Mark               time.Time
	// OwnStart es el valor del campo de inicio. Inverted: empieza después de acabar; la barra no lo usa.
	OwnStart time.Time
	Inverted bool
	// Waits son los issues abiertos que lo bloquean (solo si el ítem sigue abierto).
	Waits []Wait
	Late  bool // abierto y con la fecha pasada
}

// Wait es un issue abierto del mismo proyecto que bloquea a un ítem.
type Wait struct {
	Number int
	End    time.Time // su fecha, si está en el tablero y tiene una
	After  bool      // acaba después que el ítem que lo espera
	// Before: sin acabar después, el ítem tiene inicio propio y empieza antes de que acabe lo que espera.
	Before bool
}

// Clashes dice si las fechas contradicen la dependencia.
func (w Wait) Clashes() bool { return w.After || w.Before }

// Clashes dice si alguna dependencia del ítem la contradicen las fechas.
func (s Slot) Clashes() bool { return slices.ContainsFunc(s.Waits, Wait.Clashes) }

// DueMilestone es un hito con fecha de alguno de los ítems; el avance cuenta solo esos ítems.
type DueMilestone struct {
	ID            uuid.UUID
	ProjectSlug   string
	Title         string
	Due           time.Time
	Total, Closed int
	Late          bool // quedan ítems abiertos y la fecha pasó
}

// Schedule es el cronograma: ítems con fecha (por fecha), ítems sin ella (en el orden recibido) e hitos (por fecha).
type Schedule struct {
	Dated      []Slot
	Undated    []Slot
	Milestones []DueMilestone
}

type issueKey struct {
	project uuid.UUID
	number  int
}

// BuildSchedule arma el cronograma de shown (los ítems tras el filtro). all son todos los que quien mira puede leer: de ahí
// sale la fecha de lo que un ítem espera aunque el filtro lo deje fuera. iter, start y date (el fin) son los campos de la
// vista y pueden faltar.
func BuildSchedule(all, shown []Item, iter, start, date *Field, now time.Time) Schedule {
	today := dayOf(now)
	ends := map[issueKey]time.Time{}
	for _, it := range all {
		if it.Draft {
			continue
		}
		if sl := place(it, iter, start, date); sl.From != FromStart {
			ends[issueKey{it.ProjectID, it.Number}] = sl.End
		}
	}
	var out Schedule
	miles := map[uuid.UUID]*DueMilestone{}
	for _, it := range shown {
		sl := place(it, iter, start, date)
		if it.Open() {
			due := sl.From != FromStart && !sl.End.IsZero()
			sl.Late = due && sl.End.Before(today)
			for _, n := range it.Blockers {
				w := Wait{Number: n, End: ends[issueKey{it.ProjectID, n}]}
				w.After = !w.End.IsZero() && due && w.End.After(sl.End)
				w.Before = !w.After && !w.End.IsZero() && !sl.OwnStart.IsZero() && !sl.Inverted && w.End.After(sl.OwnStart)
				sl.Waits = append(sl.Waits, w)
			}
			// Los que no caben, primero: que el tope de nombres no los esconda.
			slices.SortStableFunc(sl.Waits, func(a, b Wait) int {
				switch {
				case a.Clashes() == b.Clashes():
					return 0
				case a.Clashes():
					return -1
				}
				return 1
			})
		}
		if sl.End.IsZero() {
			out.Undated = append(out.Undated, sl)
		} else {
			out.Dated = append(out.Dated, sl)
		}
		if it.MilestoneID != uuid.Nil && !it.MilestoneDue.IsZero() {
			m := miles[it.MilestoneID]
			if m == nil {
				m = &DueMilestone{ID: it.MilestoneID, ProjectSlug: it.ProjectSlug, Title: it.Milestone, Due: it.MilestoneDue}
				miles[it.MilestoneID] = m
			}
			m.Total++
			if !it.Open() {
				m.Closed++
			}
		}
	}
	slices.SortStableFunc(out.Dated, func(a, b Slot) int {
		if c := a.End.Compare(b.End); c != 0 {
			return c
		}
		return a.Start.Compare(b.Start)
	})
	for _, m := range miles {
		m.Late = m.Closed < m.Total && m.Due.Before(today)
		out.Milestones = append(out.Milestones, *m)
	}
	slices.SortFunc(out.Milestones, func(a, b DueMilestone) int {
		if c := a.Due.Compare(b.Due); c != 0 {
			return c
		}
		if a.ProjectSlug != b.ProjectSlug {
			if a.ProjectSlug < b.ProjectSlug {
				return -1
			}
			return 1
		}
		if a.Title < b.Title {
			return -1
		}
		return 1
	})
	return out
}

// place pone un ítem en el tiempo.
func place(it Item, iter, start, date *Field) Slot {
	sl := Slot{Item: it}
	if iter != nil {
		if v, ok := it.Values[iter.ID]; ok {
			if i, ok := iter.Iteration(v.IterationID); ok {
				sl.Iteration, sl.IterStart, sl.IterEnd = i.Title, i.Start, i.End()
				sl.BarStart, sl.BarEnd = sl.IterStart, sl.IterEnd
				sl.End, sl.From = sl.BarEnd, FromIteration
			}
		}
	}
	if date != nil {
		if v, ok := it.Values[date.ID]; ok && !v.Date.IsZero() {
			sl.Mark, sl.End, sl.From = v.Date, v.Date, FromDate
		}
	}
	if sl.End.IsZero() && !it.MilestoneDue.IsZero() {
		sl.Mark, sl.End, sl.From = it.MilestoneDue, it.MilestoneDue, FromMilestone
	}
	sl.Start = sl.End
	if !sl.BarStart.IsZero() && sl.BarStart.Before(sl.End) {
		sl.Start = sl.BarStart
	}
	if start == nil {
		return sl
	}
	v, ok := it.Values[start.ID]
	if !ok || v.Date.IsZero() {
		return sl
	}
	sl.OwnStart = v.Date
	switch {
	case sl.End.IsZero():
		sl.Start, sl.End, sl.Mark, sl.From = v.Date, v.Date, v.Date, FromStart
	case v.Date.After(sl.End):
		sl.Inverted, sl.Start = true, sl.End
	default:
		sl.Start, sl.BarStart, sl.BarEnd, sl.Mark = v.Date, v.Date, sl.End, time.Time{}
	}
	return sl
}

// TrimSlots deja como mucho limit ítems (ya ordenados por fecha): quita primero los cerrados que ya pasaron, del más antiguo al
// más reciente, y si aún sobran, los del final.
func TrimSlots(slots []Slot, limit int, now time.Time) []Slot {
	extra := len(slots) - limit
	if extra <= 0 {
		return slots
	}
	today := dayOf(now)
	out := make([]Slot, 0, limit)
	for _, sl := range slots {
		if extra > 0 && !sl.Item.Open() && sl.End.Before(today) {
			extra--
			continue
		}
		out = append(out, sl)
	}
	return out[:min(len(out), limit)]
}

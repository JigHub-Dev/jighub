package boards

// Gráficas de un tablero (docs/diseno/GRAFICAS-DE-TABLERO.md). No guardan nada: todo sale de los ítems que quien mira puede
// leer (Load) y, para el avance por iteración, de los cerrados archivados de esos mismos proyectos.

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Dimensiones integradas de un reparto. Las demás son el id de un campo de selección o de iteración.
const (
	ByOpen      = "apertura"
	ByAssignee  = "persona"
	ByType      = "tipo"
	ByProject   = "proyecto"
	ByMilestone = "hito"
)

// Topes de las gráficas.
const (
	MaxChartRows       = 30
	MaxChartIterations = 24
)

// Dimension es algo por lo que se puede repartir.
type Dimension struct{ Key, Label string }

// Bar es un grupo de un reparto.
type Bar struct {
	Label        string
	Open, Closed int
	// Points son los puntos (o el campo de esfuerzo) de los ítems del grupo; PointsDone, los de los cerrados.
	Points, PointsDone float64
}

// Total es abiertos más cerrados.
func (b Bar) Total() int { return b.Open + b.Closed }

// Breakdown es el reparto de unos ítems por una dimensión.
type Breakdown struct {
	By, Label string
	Rows      []Bar
	// Folded es cuántos grupos se juntaron en la fila «Otros».
	Folded int
	// Total y Closed cuentan ítems, una vez cada uno: en el reparto por persona la suma de las filas puede ser mayor.
	Total, Closed int
	// Effort es cómo se llama lo que se suma en Points; vacío si no hay nada que sumar.
	Effort             string
	Points, PointsDone float64
}

// Dimensions son los repartos que ofrece el tablero: primero sus campos, después lo integrado.
func (d *Data) Dimensions() []Dimension {
	var out []Dimension
	for _, f := range d.Fields {
		if f.Selectable() {
			out = append(out, Dimension{f.ID.String(), f.Name})
		}
	}
	return append(out, Dimension{ByOpen, "Abierto o cerrado"}, Dimension{ByAssignee, "Persona"}, Dimension{ByType, "Tipo"},
		Dimension{ByProject, "Proyecto"}, Dimension{ByMilestone, "Hito"})
}

// Breakdown reparte items por la dimensión by; false si el tablero no la tiene.
//
// Las filas de un campo siguen el orden de sus opciones; las demás van por nombre, nunca por cantidad (un reparto por persona
// no es una clasificación). «Sin …» va al final.
func (d *Data) Breakdown(by string, items []Item) (Breakdown, bool) {
	out := Breakdown{By: by}
	for _, dim := range d.Dimensions() {
		if dim.Key == by {
			out.Label = dim.Label
		}
	}
	if out.Label == "" {
		return out, false
	}
	out.Total, out.Closed = Totals(items)
	if out.Effort = d.EffortName(items); out.Effort != "" {
		out.Points, out.PointsDone = d.SumEffort(items)
	}
	switch by {
	case ByOpen, ByAssignee, ByType, ByProject, ByMilestone:
	default:
		for _, f := range d.Fields {
			if f.ID.String() == by {
				for _, p := range d.ProgressOf(f, items) {
					bar := Bar{Label: p.Title, Open: p.Total - p.Closed, Closed: p.Closed}
					bar.Points, bar.PointsDone = d.SumEffort(withValue(f, p.Key, items))
					out.Rows = append(out.Rows, bar)
				}
			}
		}
		out.fold()
		return out, true
	}
	named := map[string]*Bar{}
	var rest Bar // lo que no tiene valor en la dimensión
	add := func(label string, it Item) {
		b := &rest
		if label != "" {
			if b = named[label]; b == nil {
				b = &Bar{Label: label}
				named[label] = b
			}
		}
		if it.Open() {
			b.Open++
		} else {
			b.Closed++
		}
		if v, ok := d.EffortOf(it); ok {
			b.Points += v
			if !it.Open() {
				b.PointsDone += v
			}
		}
	}
	for _, it := range items {
		switch by {
		case ByOpen:
			add(openLabel(it), it)
		case ByAssignee:
			if len(it.Assignees) == 0 {
				add("", it)
			}
			for _, a := range it.Assignees {
				name := a.Name
				if a.Kind == "agent" {
					name += " (agente)"
				}
				add(name, it)
			}
		case ByType:
			add(it.Type, it)
		case ByProject:
			add(it.ProjectSlug, it)
		case ByMilestone:
			label := ""
			if it.Milestone != "" {
				label = it.ProjectSlug + " · " + it.Milestone
			}
			add(label, it)
		}
	}
	for _, b := range named {
		out.Rows = append(out.Rows, *b)
	}
	slices.SortFunc(out.Rows, func(a, b Bar) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)), cmp.Compare(a.Label, b.Label))
	})
	out.fold()
	if rest.Total() > 0 {
		rest.Label = map[string]string{ByAssignee: "Sin asignar", ByType: "Sin tipo", ByProject: "Borradores", ByMilestone: "Sin hito"}[by]
		out.Rows = append(out.Rows, rest)
	}
	return out, true
}

// withValue son los ítems de una opción o iteración del campo; con key vacía, los que no tienen ninguna de las suyas.
func withValue(f Field, key string, items []Item) []Item {
	known := map[string]bool{}
	for _, o := range f.Options {
		known[o.ID.String()] = true
	}
	for _, i := range f.Iterations {
		known[i.ID.String()] = true
	}
	var out []Item
	for _, it := range items {
		k := ""
		if v, ok := it.Values[f.ID]; ok {
			if f.Kind == KindSelect {
				k = v.OptionID.String()
			} else {
				k = v.IterationID.String()
			}
		}
		if !known[k] {
			k = ""
		}
		if k == key {
			out = append(out, it)
		}
	}
	return out
}

// fold junta en «Otros» los grupos que pasan del tope.
func (b *Breakdown) fold() {
	if len(b.Rows) <= MaxChartRows {
		return
	}
	other := Bar{Label: "Otros"}
	for _, r := range b.Rows[MaxChartRows:] {
		other.Open += r.Open
		other.Closed += r.Closed
		other.Points += r.Points
		other.PointsDone += r.PointsDone
		b.Folded++
	}
	b.Rows = append(b.Rows[:MaxChartRows:MaxChartRows], other)
}

func openLabel(it Item) string {
	switch {
	case it.Draft:
		return "Borrador"
	case it.Open():
		return "Abierto"
	case it.CloseReason == "not_planned":
		return "Cerrado: no se hará"
	case it.CloseReason == "duplicate":
		return "Cerrado: duplicado"
	case it.CloseReason == "resolved":
		return "Cerrado: resuelto"
	}
	return "Cerrado"
}

// Tally son N ítems de una iteración: si están cerrados y qué día (UTC) se cerraron.
type Tally struct {
	Iteration uuid.UUID
	Closed    bool
	ClosedOn  time.Time
	N         int
	Points    float64
}

// Tallies cuenta los ítems que tienen una iteración del campo f.
func Tallies(f Field, items []Item) []Tally {
	var out []Tally
	for _, it := range items {
		v, ok := it.Values[f.ID]
		if !ok || v.IterationID == uuid.Nil {
			continue
		}
		t := Tally{Iteration: v.IterationID, Closed: !it.Open(), N: 1}
		if t.Closed && it.ClosedAt != nil {
			t.ClosedOn = dayOf(it.ClosedAt.UTC())
		}
		out = append(out, t)
	}
	return out
}

// EffortTallies es Tallies con los puntos de cada ítem (EffortOf).
func (d *Data) EffortTallies(f Field, items []Item) []Tally {
	var out []Tally
	for _, it := range items {
		t := Tallies(f, []Item{it})
		if len(t) == 0 {
			continue
		}
		t[0].Points, _ = d.EffortOf(it)
		out = append(out, t[0])
	}
	return out
}

// ArchivedTallies cuenta los issues cerrados y archivados del tablero que tienen iteración en el campo, solo de los proyectos
// que readable deja ver. Sin ellos, una automatización que archiva lo cerrado borraría lo hecho del avance. effort es el campo
// numérico que mide el esfuerzo del tablero (Data.EffortField); uuid.Nil: los puntos salen de la estimación de los issues.
func (s *Service) ArchivedTallies(ctx context.Context, b Board, fieldID uuid.UUID, readable func(uuid.UUID) bool, effort uuid.UUID) ([]Tally, error) {
	rows, err := s.pool.Query(ctx, `SELECT bi.project_id, v.iteration_id, (i.closed_at AT TIME ZONE 'UTC')::date, count(*)::int,
  COALESCE(sum(CASE WHEN $3::uuid = '00000000-0000-0000-0000-000000000000'::uuid
    THEN (CASE WHEN EXISTS (SELECT 1 FROM project_estimates pe WHERE pe.project_id = bi.project_id) THEN i.estimate END)::float8
    ELSE (SELECT ev.number_value FROM board_values ev WHERE ev.item_id = bi.id AND ev.field_id = $3::uuid) END), 0)::float8
FROM board_items bi
JOIN issues i ON i.project_id = bi.project_id AND i.number = bi.issue_number
JOIN board_values v ON v.item_id = bi.id AND v.field_id = $2
WHERE bi.board_id = $1 AND bi.archived_at IS NOT NULL AND i.state = 'closed' AND v.iteration_id IS NOT NULL AND jighub_asunto_abierto(bi.project_id, 'issue')
GROUP BY 1, 2, 3`, b.ID, fieldID, effort)
	if err != nil {
		return nil, err
	}
	var out []Tally
	var project, iteration uuid.UUID
	var day *time.Time
	var n int
	var points float64
	_, err = pgx.ForEachRow(rows, []any{&project, &iteration, &day, &n, &points}, func() error {
		if readable == nil || !readable(project) {
			return nil
		}
		t := Tally{Iteration: iteration, Closed: true, N: n, Points: points}
		if day != nil {
			t.ClosedOn = dayOf(*day)
		}
		out = append(out, t)
		return nil
	})
	return out, err
}

// IterationProgress es lo hecho de una iteración.
type IterationProgress struct {
	ID            uuid.UUID
	Title         string
	Start, End    time.Time
	Current       bool
	Total, Closed int
	// Points y PointsDone son lo mismo en puntos (Data.EffortTallies); cero si no hay nada que sumar.
	Points, PointsDone float64
}

// IterationsProgress da hechos y total de cada iteración del campo, por fecha. Con más de MaxChartIterations se queda con las
// que rodean a la de hoy y dice cuántas dejó fuera.
func IterationsProgress(f Field, tallies []Tally, today time.Time) (rows []IterationProgress, omitted int) {
	its := byStart(f)
	if n := len(its); n > MaxChartIterations {
		end := min(n, lastStarted(its, today)+5) // la de hoy y cuatro por delante
		end = max(end, MaxChartIterations)
		its, omitted = its[end-MaxChartIterations:end], n-MaxChartIterations
	}
	idx := map[uuid.UUID]int{}
	for _, it := range its {
		idx[it.ID] = len(rows)
		rows = append(rows, IterationProgress{ID: it.ID, Title: it.Title, Start: it.Start, End: it.End(), Current: it.Contains(today)})
	}
	for _, t := range tallies {
		if i, ok := idx[t.Iteration]; ok {
			rows[i].Total += t.N
			rows[i].Points += t.Points
			if t.Closed {
				rows[i].Closed += t.N
				rows[i].PointsDone += t.Points
			}
		}
	}
	return rows, omitted
}

func byStart(f Field) []Iteration {
	its := slices.Clone(f.Iterations)
	slices.SortStableFunc(its, func(a, b Iteration) int { return a.Start.Compare(b.Start) })
	return its
}

// lastStarted es la posición de la última iteración ya empezada; 0 si ninguna empezó.
func lastStarted(its []Iteration, today time.Time) int {
	last := 0
	for i, it := range its {
		if !it.Start.After(today) {
			last = i
		}
	}
	return last
}

// PickIteration es la iteración del día a día: la pedida, la de hoy, la última empezada o, si ninguna empezó, la primera.
func PickIteration(f Field, id string, today time.Time) (Iteration, bool) {
	its := byStart(f)
	if len(its) == 0 {
		return Iteration{}, false
	}
	for _, it := range its {
		if it.ID.String() == id {
			return it, true
		}
	}
	if it, ok := CurrentIteration(f, today); ok {
		return it, true
	}
	return its[lastStarted(its, today)], true
}

// DayPoint es lo hecho al acabar un día.
type DayPoint struct {
	Day  time.Time
	Done int
}

// Burnup es el día a día de una iteración. Total es el de hoy: no se guarda cuándo entró cada ítem.
type Burnup struct {
	Iteration Iteration
	Days      []DayPoint // vacío si todavía no empezó
	Total     int
	After     int // hechos después del último día
}

// BurnupOf arma el día a día: lo cerrado antes de empezar cuenta desde el primer día.
func BurnupOf(it Iteration, tallies []Tally, today time.Time) Burnup {
	out := Burnup{Iteration: it}
	perDay := map[time.Time]int{}
	done := 0
	for _, t := range tallies {
		if t.Iteration != it.ID {
			continue
		}
		out.Total += t.N
		switch {
		case !t.Closed:
		case t.ClosedOn.Before(it.Start):
			done += t.N
		case t.ClosedOn.After(it.End()):
			out.After += t.N
		default:
			perDay[t.ClosedOn] += t.N
		}
	}
	for d := it.Start; !d.After(it.End()) && !d.After(today); d = d.AddDate(0, 0, 1) {
		done += perDay[d]
		out.Days = append(out.Days, DayPoint{Day: d, Done: done})
	}
	return out
}

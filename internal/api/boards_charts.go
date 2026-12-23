package api

import (
	"net/http"
	"strings"

	"jighub/internal/boards"
	"jighub/internal/campoerr"
)

// GET …/boards/{number}/charts: las cifras de las gráficas de un tablero (docs/diseno/GRAFICAS-DE-TABLERO.md). Los permisos son
// los de los ítems, y todo sale de los que quien pide puede leer: aquí no se dice cuántos hay ocultos.

const chartQueryMax = 500

type chartRowJSON struct {
	Label  string `json:"label"`
	Open   int    `json:"open"`
	Closed int    `json:"closed"`
	Total  int    `json:"total"`
	// Points suma el campo de esfuerzo del tablero o, sin él, la estimación de cada issue (`points_name` dice cuál).
	Points     float64 `json:"points,omitempty"`
	PointsDone float64 `json:"points_done,omitempty"`
}

type chartIterationJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
	Current  bool   `json:"current"`
	Total    int    `json:"total"`
	Closed   int    `json:"closed"`
	// Como en las filas del reparto.
	Points     float64 `json:"points,omitempty"`
	PointsDone float64 `json:"points_done,omitempty"`
}

type chartDayJSON struct {
	Date  string `json:"date"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

type chartBurnupJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Total es el de hoy: no se guarda cuándo entró cada ítem en la iteración.
	Total          int            `json:"total"`
	ClosedAfterEnd int            `json:"closed_after_end"`
	Days           []chartDayJSON `json:"days"`
}

type chartsJSON struct {
	By           string         `json:"by"`
	Label        string         `json:"label"`
	Rows         []chartRowJSON `json:"rows"`
	FoldedGroups int            `json:"folded_groups"`
	TotalItems   int            `json:"total_items"`
	ClosedItems  int            `json:"closed_items"`
	PointsName   string         `json:"points_name,omitempty"`
	TotalPoints  float64        `json:"total_points,omitempty"`
	PointsDone   float64        `json:"points_done,omitempty"`
	// Iterations está vacío si el tablero no tiene un campo de iteración.
	Iterations        []chartIterationJSON `json:"iterations"`
	OmittedIterations int                  `json:"omitted_iterations"`
	Burnup            *chartBurnupJSON     `json:"burnup,omitempty"`
}

func (a *boardAPI) boardCharts(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardOf(w, r, c)
	if !good {
		return
	}
	readable := a.Access.Readable(r.Context(), c.actor)
	d, err := a.Boards.Load(r.Context(), b, readable)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	q := r.URL.Query()
	text := q.Get("q")
	if len(text) > chartQueryMax {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "El filtro es demasiado largo.", campoerr.Dato{Field: "q", Max: chartQueryMax})
		return
	}
	now := a.Boards.Today()
	items := d.Apply(a.Boards.CurrentNames(r.Context(), boards.ParseFilter(text, d.Fields)), now)

	by := strings.TrimSpace(q.Get("by"))
	if by == "" {
		by = d.Dimensions()[0].Key
	}
	split, found := d.Breakdown(by, items)
	if !found {
		if f, ok := fieldFrom(d, by); ok { // un campo por su nombre
			split, found = d.Breakdown(f.ID.String(), items)
		}
	}
	if !found {
		failChoice(w, http.StatusNotFound, "not_found", "by", boardChartKeys(d))
		return
	}
	out := chartsJSON{By: split.By, Label: split.Label, Rows: []chartRowJSON{}, FoldedGroups: split.Folded,
		TotalItems: split.Total, ClosedItems: split.Closed, Iterations: []chartIterationJSON{},
		PointsName: split.Effort, TotalPoints: split.Points, PointsDone: split.PointsDone}
	for _, row := range split.Rows {
		out.Rows = append(out.Rows, chartRowJSON{Label: row.Label, Open: row.Open, Closed: row.Closed, Total: row.Total(), Points: row.Points, PointsDone: row.PointsDone})
	}

	iter, valid := scheduleField(d, q.Get("iteration_field"), boards.KindIteration)
	if !valid {
		a.failBoard(w, boards.ErrField)
		return
	}
	if iter != nil {
		tallies := d.EffortTallies(*iter, items)
		if strings.TrimSpace(text) == "" {
			effort, _ := d.EffortField()
			old, err := a.Boards.ArchivedTallies(r.Context(), b, iter.ID, readable, effort.ID)
			if err != nil {
				a.failBoard(w, err)
				return
			}
			tallies = append(tallies, old...)
		}
		rows, omitted := boards.IterationsProgress(*iter, tallies, now)
		out.OmittedIterations = omitted
		for _, it := range rows {
			out.Iterations = append(out.Iterations, chartIterationJSON{ID: it.ID.String(), Title: it.Title, StartsOn: it.Start.Format("2006-01-02"),
				EndsOn: it.End.Format("2006-01-02"), Current: it.Current, Total: it.Total, Closed: it.Closed, Points: it.Points, PointsDone: it.PointsDone})
		}
		if it, found := boards.PickIteration(*iter, q.Get("iteration"), now); found {
			burn := boards.BurnupOf(it, tallies, now)
			j := &chartBurnupJSON{ID: it.ID.String(), Title: it.Title, Total: burn.Total, ClosedAfterEnd: burn.After, Days: []chartDayJSON{}}
			for _, p := range burn.Days {
				j.Days = append(j.Days, chartDayJSON{Date: p.Day.Format("2006-01-02"), Done: p.Done, Total: burn.Total})
			}
			out.Burnup = j
		}
	}
	ok(w, out)
}

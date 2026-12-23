package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/boards"
)

// GET …/boards/{number}/schedule: el cronograma de un tablero (docs/diseno/CRONOGRAMA.md). Los permisos son los de los ítems,
// y todo sale de los que quien pide puede leer: aquí no se dice cuántos hay ocultos.

const (
	scheduleLimit = 100
	scheduleMax   = 500
)

type scheduleWaitJSON struct {
	Number int     `json:"number"`
	EndsOn *string `json:"ends_on,omitempty"`
	// EndsAfter dice que lo que se espera acaba después que el ítem que lo espera.
	EndsAfter bool `json:"ends_after"`
	// StartsBefore: sin acabar después, el ítem tiene inicio propio y empieza antes de que acabe lo que espera.
	StartsBefore bool   `json:"starts_before"`
	URL          string `json:"url"`
}

type scheduleItemJSON struct {
	ID      string `json:"id"`
	Type    string `json:"type"` // issue | draft
	Title   string `json:"title"`
	Project string `json:"project,omitempty"`
	Number  int    `json:"number,omitempty"`
	State   string `json:"state,omitempty"`
	URL     string `json:"url,omitempty"`
	// StartsOn y EndsOn faltan en un ítem sin fecha. From dice de dónde sale EndsOn: date, iteration o milestone; con start
	// el ítem solo tiene inicio y no trae EndsOn. StartsOn posterior a EndsOn: las fechas están cruzadas.
	StartsOn  *string            `json:"starts_on,omitempty"`
	EndsOn    *string            `json:"ends_on,omitempty"`
	From      string             `json:"from,omitempty"`
	Iteration string             `json:"iteration,omitempty"`
	Milestone string             `json:"milestone,omitempty"`
	Late      bool               `json:"late"`
	WaitsFor  []scheduleWaitJSON `json:"waits_for"`
}

type scheduleMilestoneJSON struct {
	Project string `json:"project"`
	Title   string `json:"title"`
	DueOn   string `json:"due_on"`
	// Total y Closed cuentan solo los ítems de este tablero.
	Total  int  `json:"total"`
	Closed int  `json:"closed"`
	Late   bool `json:"late"`
}

type scheduleJSON struct {
	// Items van por fecha; los que no tienen, al final.
	Items           []scheduleItemJSON      `json:"items"`
	Milestones      []scheduleMilestoneJSON `json:"milestones"`
	TotalItems      int                     `json:"total_items"`
	TotalMilestones int                     `json:"total_milestones"`
	Truncated       bool                    `json:"truncated"`
}

func dayJSON(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}

// scheduleField elige el campo del cronograma: el nombrado (id o nombre), «none» ninguno, o el primero de ese tipo.
func scheduleField(d *boards.Data, ref, kind string) (*boards.Field, bool) {
	ref = strings.TrimSpace(ref)
	switch {
	case ref == "none":
		return nil, true
	case ref != "":
		f, found := fieldFrom(d, ref)
		return &f, found && f.Kind == kind
	}
	for i := range d.Fields {
		if d.Fields[i].Kind == kind {
			return &d.Fields[i], true
		}
	}
	return nil, true
}

func (a *boardAPI) boardSchedule(w http.ResponseWriter, r *http.Request, c caller) {
	org, b, good := a.boardOf(w, r, c)
	if !good {
		return
	}
	d, err := a.Boards.Load(r.Context(), b, a.Access.Readable(r.Context(), c.actor))
	if err != nil {
		a.failBoard(w, err)
		return
	}
	q := r.URL.Query()
	iter, ok1 := scheduleField(d, q.Get("iteration"), boards.KindIteration)
	// El inicio solo si se pide; sin «date», el fin es el primer campo de fecha que no sea el de inicio.
	var start *boards.Field
	ok3 := true
	if ref := strings.TrimSpace(q.Get("start")); ref != "" && ref != "none" {
		start, ok3 = scheduleField(d, ref, boards.KindDate)
	}
	date, ok2 := scheduleField(d, q.Get("date"), boards.KindDate)
	if strings.TrimSpace(q.Get("date")) == "" && start != nil {
		date = nil
		for i := range d.Fields {
			if d.Fields[i].Kind == boards.KindDate && d.Fields[i].ID != start.ID {
				date = &d.Fields[i]
				break
			}
		}
	}
	if !ok1 || !ok2 || !ok3 {
		a.failBoard(w, boards.ErrField)
		return
	}
	limit := scheduleLimit
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		limit = min(n, scheduleMax)
	}
	now := a.Boards.Today()
	shown := d.Apply(a.Boards.CurrentNames(r.Context(), boards.ParseFilter(q.Get("q"), d.Fields)), now)
	sch := boards.BuildSchedule(d.Items, shown, iter, start, date, now)

	out := scheduleJSON{Items: []scheduleItemJSON{}, Milestones: []scheduleMilestoneJSON{},
		TotalItems: len(sch.Dated) + len(sch.Undated), TotalMilestones: len(sch.Milestones)}
	slots := boards.TrimSlots(sch.Dated, limit, now)
	slots = append(slots[:len(slots):len(slots)], sch.Undated[:min(len(sch.Undated), limit-len(slots))]...)
	base := a.boardBase()
	for _, sl := range slots {
		it := sl.Item
		j := scheduleItemJSON{ID: it.ID.String(), Type: "draft", Title: it.Title, StartsOn: dayJSON(sl.Start), EndsOn: dayJSON(sl.End),
			From: sl.From, Iteration: sl.Iteration, Late: sl.Late, WaitsFor: []scheduleWaitJSON{}}
		if !sl.OwnStart.IsZero() {
			j.StartsOn = dayJSON(sl.OwnStart)
		}
		if sl.From == boards.FromStart {
			j.EndsOn = nil
		}
		if !it.Draft {
			j.Type, j.Project, j.Number, j.State, j.Milestone = "issue", it.ProjectSlug, it.Number, it.State, it.Milestone
			j.URL = base + it.Path(org.Slug)
		}
		for _, wt := range sl.Waits[:min(len(sl.Waits), boards.MaxWaits)] {
			j.WaitsFor = append(j.WaitsFor, scheduleWaitJSON{Number: wt.Number, EndsOn: dayJSON(wt.End), EndsAfter: wt.After, StartsBefore: wt.Before,
				URL: base + "/" + org.Slug + "/" + it.ProjectSlug + "/issues/" + strconv.Itoa(wt.Number)})
		}
		out.Items = append(out.Items, j)
	}
	for _, m := range sch.Milestones[:min(len(sch.Milestones), boards.MaxMilestones)] {
		out.Milestones = append(out.Milestones, scheduleMilestoneJSON{Project: m.ProjectSlug, Title: m.Title, DueOn: m.Due.Format("2006-01-02"),
			Total: m.Total, Closed: m.Closed, Late: m.Late})
	}
	out.Truncated = out.TotalItems > len(out.Items) || out.TotalMilestones > len(out.Milestones)
	ok(w, out)
}

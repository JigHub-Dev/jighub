package issues

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// La página de un hito: sus issues abiertas (en el orden puesto a mano) y cerradas, y el avance en el tiempo
// (docs/diseno/HITOS.md).

// Topes de la página de un hito.
const (
	// MaxMilestoneOrder es hasta cuántas issues abiertas se ordenan a mano: cada movimiento reescribe el puesto de todas.
	MaxMilestoneOrder = 500
	// MaxChartPoints es cuántos puntos lleva la gráfica, dure lo que dure el hito.
	MaxChartPoints = 60
)

// Movimientos de una issue dentro de su hito.
const (
	MoveUp    = "arriba"
	MoveDown  = "abajo"
	MoveFirst = "primero"
	MoveLast  = "ultimo"
)

var (
	ErrMilestoneOrderMax = errors.New("este hito tiene demasiadas issues abiertas para ordenarlas a mano (como mucho " + strconv.Itoa(MaxMilestoneOrder) + ")")
	ErrMilestoneMove     = errors.New("movimiento desconocido: arriba, abajo, primero o ultimo")
)

// MilestonePoint es un día de la gráfica: cuántas de las issues de hoy existían y cuántas estaban cerradas.
type MilestonePoint struct {
	Day    time.Time
	Total  int
	Closed int
}

// MilestoneDetail es lo que enseña la página de un hito.
type MilestoneDetail struct {
	Milestone Milestone
	State     string // open | closed: qué lista se pidió
	Issues    []Issue
	Page      int
	Pages     int
	First     int  // puesto (desde 0) de la primera de la página en la lista entera
	Orderable bool // las abiertas caben en el tope de orden a mano
	Points    []MilestonePoint
	// Forecast es cuándo quedaría sin abiertas al ritmo de los últimos PaceDays (ritmo.go); nil si no se puede decir.
	Forecast *time.Time
}

// MilestoneDetail lee un hito con una página de sus issues. state es open (por defecto) o closed; una página pasada del final
// da la última.
func (s *Service) MilestoneDetail(ctx context.Context, p conv.Project, id uuid.UUID, state string, page int) (MilestoneDetail, error) {
	if state != "closed" {
		state = "open"
	}
	out := MilestoneDetail{State: state, Page: 1}
	m, err := s.q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrMilestone
	} else if err != nil {
		return out, err
	}
	counts, err := s.q.CountMilestoneIssues(ctx, store.CountMilestoneIssuesParams{ProjectID: p.ID, MilestoneID: &id})
	if err != nil {
		return out, err
	}
	var open, closed, pending, done, unestimated int64
	for _, c := range counts {
		if c.State == "open" {
			open, pending, unestimated = c.N, c.Points, c.Unestimated
		} else {
			closed, done = c.N, c.Points
		}
	}
	out.Milestone = milestoneOf(m, open, closed)
	scale, err := s.EstimateScale(ctx, p.ID)
	if err != nil {
		return out, err
	}
	if scale != "" {
		out.Milestone.Estimates, out.Milestone.PointsTotal, out.Milestone.PointsDone, out.Milestone.Unestimated = true, int(pending+done), int(done), int(unestimated)
	}
	out.Orderable = open <= MaxMilestoneOrder

	total := out.Milestone.Open
	if state == "closed" {
		total = out.Milestone.Closed
	}
	out.Pages = (total + PerPage - 1) / PerPage
	out.Page = max(1, min(page, out.Pages))
	out.First = (out.Page - 1) * PerPage

	rows, err := s.q.MilestoneIssueNumbers(ctx, store.MilestoneIssueNumbersParams{ProjectID: p.ID, MilestoneID: &id, State: state,
		MaxRows: PerPage, SkipRows: int32(out.First)})
	if err != nil {
		return out, err
	}
	if len(rows) > 0 { // sin números, la búsqueda de abajo no filtraría y daría todos
		nums := make([]int, len(rows))
		for i, n := range rows {
			nums[i] = int(n)
		}
		found, err := s.all(ctx, []conv.Project{p}, Query{Numbers: nums}, len(nums))
		if err != nil {
			return out, err
		}
		slices.SortFunc(found, func(a, b Issue) int { return slices.Index(nums, a.Number) - slices.Index(nums, b.Number) })
		out.Issues = found
	}

	opened, err := s.q.MilestoneOpenedDays(ctx, store.MilestoneOpenedDaysParams{ProjectID: p.ID, MilestoneID: &id})
	if err != nil {
		return out, err
	}
	shut, err := s.q.MilestoneClosedDays(ctx, store.MilestoneClosedDaysParams{ProjectID: p.ID, MilestoneID: &id})
	if err != nil {
		return out, err
	}
	od := make([]dayCount, 0, len(opened))
	for _, r := range opened {
		od = append(od, dayCount{r.Day, int(r.N)})
	}
	cd := make([]dayCount, 0, len(shut))
	for _, r := range shut {
		cd = append(cd, dayCount{r.Day, int(r.N)})
	}
	end := time.Now().UTC()
	if m.State == "closed" && m.ClosedAt.Valid { // un hito cerrado deja de avanzar ese día
		end = m.ClosedAt.Time.UTC()
	}
	out.Points = chartPoints(od, cd, end)
	if m.State == "open" {
		since, recent := paceSince(end), 0
		for _, d := range cd {
			if d.Day >= since {
				recent += d.N
			}
		}
		out.Forecast = Forecast(out.Milestone.Open, recent, end)
	}
	return out, nil
}

type dayCount struct {
	Day string // AAAA-MM-DD
	N   int
}

// chartPoints acumula por días y deja como mucho MaxChartPoints, repartidos por igual, con el primero (en cero, la víspera de
// la primera issue) y el último (hasta, o el último día con datos si es posterior) siempre dentro. Las dos listas llegan
// ordenadas por día.
func chartPoints(opened, closed []dayCount, until time.Time) []MilestonePoint {
	if len(opened) == 0 {
		return nil
	}
	day := func(s string) time.Time {
		t, _ := time.Parse(time.DateOnly, s)
		return t
	}
	start := day(opened[0].Day)
	if len(closed) > 0 && day(closed[0].Day).Before(start) {
		start = day(closed[0].Day)
	}
	start = start.AddDate(0, 0, -1)
	y, mo, d := until.Date()
	end := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
	for _, l := range [][]dayCount{opened, closed} {
		if len(l) > 0 && day(l[len(l)-1].Day).After(end) {
			end = day(l[len(l)-1].Day)
		}
	}
	span := int((end.Unix() - start.Unix()) / 86400)
	n := min(span+1, MaxChartPoints)
	out := make([]MilestonePoint, 0, n)
	var total, done, i, j int
	for k := range n {
		at := start.AddDate(0, 0, (k*span+(n-1)/2)/max(1, n-1))
		key := at.Format(time.DateOnly)
		for ; i < len(opened) && opened[i].Day <= key; i++ {
			total += opened[i].N
		}
		for ; j < len(closed) && closed[j].Day <= key; j++ {
			done += closed[j].N
		}
		out = append(out, MilestonePoint{Day: at, Total: total, Closed: done})
	}
	return out
}

// moveNumber devuelve order con number movido; false si no está.
func moveNumber(order []int32, number int32, move string) ([]int32, bool, error) {
	at := slices.Index(order, number)
	if at < 0 {
		return order, false, nil
	}
	to := at
	switch move {
	case MoveUp:
		to = max(0, at-1)
	case MoveDown:
		to = min(len(order)-1, at+1)
	case MoveFirst:
		to = 0
	case MoveLast:
		to = len(order) - 1
	default:
		return order, false, ErrMilestoneMove
	}
	out := slices.Delete(slices.Clone(order), at, at+1)
	return slices.Insert(out, to, number), true, nil
}

// MoveInMilestone mueve una issue abierta dentro del orden de su hito y da su puesto nuevo (desde 0). Quien llama ya
// comprobó que puede gestionar issues (project.land).
func (s *Service) MoveInMilestone(ctx context.Context, p conv.Project, id uuid.UUID, number int, move string) (int, error) {
	pos := 0
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LockMilestoneOrder(ctx, store.LockMilestoneOrderParams{ProjectID: p.ID, ID: id}); errors.Is(err, pgx.ErrNoRows) {
			return ErrMilestone
		} else if err != nil {
			return err
		}
		order, err := q.MilestoneIssueNumbers(ctx, store.MilestoneIssueNumbersParams{ProjectID: p.ID, MilestoneID: &id, State: "open",
			MaxRows: MaxMilestoneOrder + 1})
		if err != nil {
			return err
		}
		if len(order) > MaxMilestoneOrder {
			return ErrMilestoneOrderMax
		}
		next, found, err := moveNumber(order, int32(number), move)
		if err != nil {
			return err
		}
		if !found { // se cerró, cambió de hito o no existe
			return ErrNotFound
		}
		pos = slices.Index(next, int32(number))
		return q.SaveMilestoneOrder(ctx, store.SaveMilestoneOrderParams{ProjectID: p.ID, MilestoneID: &id, Numbers: next})
	})
	return pos, err
}

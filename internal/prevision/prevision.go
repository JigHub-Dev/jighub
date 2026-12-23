// Package prevision estima a qué hora se queda el enjambre sin trabajo o sin presupuesto
// (docs/diseno/PREVISION-DEL-ENJAMBRE.md). Es una regla de tres con el ritmo de las últimas horas sobre lo que jighub ya
// guarda: las tareas de la cola que se terminaron y el gasto que se declaró. Con pocos datos no da ninguna hora y dice por qué.
//
// Las frases salen de aquí, para que la web, la API, /mcp y jh digan lo mismo. Las horas van en UTC.
package prevision

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/presupuesto"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

const (
	// Window es de cuánto atrás sale el ritmo.
	Window = 6 * time.Hour
	// MinSpan es lo menos que tienen que abarcar los datos para dar un ritmo.
	MinSpan = time.Hour
	// MinDone son las tareas terminadas en Window que hacen falta para decir cuándo se vacía la cola.
	MinDone = 5
	// MinSends son los envíos de gasto, en momentos distintos de Window, que hacen falta para decir un ritmo de gasto.
	MinSends = 3
	// Quiet: sin nada nuevo desde hace más, el ritmo ya no se sostiene y no se da hora.
	Quiet = 2 * time.Hour
	// Horizon es hasta dónde se da una hora: seis horas de datos no dicen nada de la semana que viene.
	Horizon = 48 * time.Hour

	maxRows    = 5000 // filas de gasto que se suman
	maxBudgets = 20   // presupuestos que se cuentan
)

// Note es lo que acompaña siempre a la previsión.
const Note = "Es una estimación: supone que se sigue al ritmo de las últimas 6 horas, no cuenta lo que se añada a la cola y del gasto solo sabe lo declarado."

// Los estados de un presupuesto en la previsión.
const (
	Estimate     = "estimate"          // lleva hora
	LastsPeriod  = "lasts_period"      // se renueva antes de agotarse
	Beyond       = "beyond_horizon"    // no se agota en Horizon
	Insufficient = "insufficient_data" // pocos datos: sin hora
	Spent        = "spent"             // frenado o sin nada que gastar
)

// Forecast es la previsión de un proyecto.
type Forecast struct {
	Note  string         `json:"note"`
	Queue *QueueForecast `json:"queue,omitempty"` // nil: el proyecto no usa la cola de agentes
	// Spend es el ritmo del gasto declarado de todo el proyecto; nil: no se declaró nada en las últimas horas.
	Spend   *SpendForecast   `json:"spend,omitempty"`
	Budgets []BudgetForecast `json:"budgets"`
	Omitted int              `json:"budgets_omitted,omitempty"` // presupuestos que no se cuentan
}

// QueueForecast es cuándo se vaciaría la cola de agentes.
type QueueForecast struct {
	Pending   int `json:"pending"`      // lo que el enjambre todavía puede terminar
	ForPerson int `json:"needs_person"` // lo que espera a una persona: no cuenta en pending
	Done      int `json:"done"`         // tareas entradas o terminadas en las últimas horas
	// Minutes es lo que abarcan esas tareas; PerHour y EmptyAt faltan si no se pueden decir.
	Minutes int        `json:"measured_minutes,omitempty"`
	PerHour float64    `json:"per_hour,omitempty"`
	EmptyAt *time.Time `json:"empty_at,omitempty"`
	Summary string     `json:"summary"`
}

// SpendForecast es el ritmo del gasto declarado.
type SpendForecast struct {
	Sends   int    `json:"sends"` // momentos distintos en que se declaró
	Minutes int    `json:"measured_minutes,omitempty"`
	PerHour int64  `json:"per_hour,omitempty"`
	Summary string `json:"summary"`
}

// BudgetForecast es cuándo se agotaría un presupuesto, el del proyecto o el de un agente.
type BudgetForecast struct {
	Scope       string     `json:"scope"` // project o agent
	Agent       string     `json:"agent,omitempty"`
	Period      string     `json:"period"`     // day, week o month
	PeriodEnd   time.Time  `json:"period_end"` // cuándo se renueva
	Remaining   int64      `json:"remaining"`
	State       string     `json:"state"` // estimate, lasts_period, beyond_horizon, insufficient_data o spent
	Sends       int        `json:"sends"`
	Minutes     int        `json:"measured_minutes,omitempty"`
	PerHour     int64      `json:"per_hour,omitempty"`
	ExhaustedAt *time.Time `json:"exhausted_at,omitempty"`
	Summary     string     `json:"summary"`
}

// Lines son las frases, en el orden en que se enseñan.
func (f *Forecast) Lines() []string {
	if f == nil {
		return nil
	}
	var out []string
	if f.Queue != nil {
		out = append(out, f.Queue.Summary)
	}
	if f.Spend != nil {
		out = append(out, f.Spend.Summary)
	}
	for _, b := range f.Budgets {
		out = append(out, b.Summary)
	}
	if f.Omitted > 0 {
		out = append(out, "Presupuestos sin contar: "+strconv.Itoa(f.Omitted)+".")
	}
	return out
}

// HasTime dice si da alguna hora.
func (f *Forecast) HasTime() bool {
	if f == nil {
		return false
	}
	return f.Queue != nil && f.Queue.EmptyAt != nil ||
		slices.ContainsFunc(f.Budgets, func(b BudgetForecast) bool { return b.ExhaustedAt != nil })
}

// Sources son de dónde sale la previsión. Budgets e Issues nil: esa instalación no tiene esa parte.
type Sources struct {
	Q       store.Querier
	Budgets *presupuesto.Service
	Issues  *issues.Service
}

// Load estima el proyecto. Quien llama ya comprobó que quien lee es miembro. nil sin error: no hay nada que decir.
func (s Sources) Load(ctx context.Context, p store.Project, cp conv.Project) (*Forecast, error) {
	now := time.Now()
	if s.Budgets != nil {
		now = s.Budgets.Clock()
	}
	out := &Forecast{Note: Note, Budgets: []BudgetForecast{}}
	if s.Issues != nil && !secciones.Off(p, secciones.Issues) {
		q, err := s.queue(ctx, p, cp, now)
		if err != nil {
			return nil, err
		}
		out.Queue = q
	}
	since := now.Add(-Window)
	// Un día de margen a cada lado: el día lo pone la máquina que gasta, con su hora.
	rows, err := s.Q.ForecastSpend(ctx, store.ForecastSpendParams{ProjectID: p.ID, Since: pgtype.Timestamptz{Time: since, Valid: true},
		SinceDay: pgtype.Date{Time: since.UTC().AddDate(0, 0, -1), Valid: true}, UntilDay: pgtype.Date{Time: now.UTC().AddDate(0, 0, 1), Valid: true},
		MaxRows: maxRows})
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		out.Spend = spendForecast(sendsOf(rows, nil), now)
	}
	if s.Budgets != nil {
		states, err := s.Budgets.List(ctx, p)
		if err != nil {
			return nil, err
		}
		for _, st := range states {
			out.Budgets = append(out.Budgets, budgetForecast(st, sendsOf(rows, st.Agent), now))
		}
		sortBudgets(out.Budgets)
		if n := len(out.Budgets); n > maxBudgets {
			out.Budgets, out.Omitted = out.Budgets[:maxBudgets], n-maxBudgets
		}
	}
	if out.Queue == nil && out.Spend == nil && len(out.Budgets) == 0 {
		return nil, nil
	}
	return out, nil
}

// queueData es lo que se sabe de la cola.
type queueData struct {
	Pending, ForPerson, Done int
	Started, Latest          time.Time // de las terminadas; cero sin ninguna
	Halted, Paused           bool
}

// add suma unas tareas terminadas.
func (d *queueData) add(done int, started, latest pgtype.Timestamptz) {
	if done == 0 {
		return
	}
	d.Done += done
	if d.Started.IsZero() || started.Time.Before(d.Started) {
		d.Started = started.Time
	}
	if latest.Time.After(d.Latest) {
		d.Latest = latest.Time
	}
}

func (s Sources) queue(ctx context.Context, p store.Project, cp conv.Project, now time.Time) (*QueueForecast, error) {
	limits, err := s.Issues.QueueLimits(ctx, cp)
	if err != nil {
		return nil, err
	}
	left, err := s.Q.ForecastQueuePending(ctx, store.ForecastQueuePendingParams{ProjectID: p.ID, MaxTries: int32(limits.Tries)})
	if err != nil {
		return nil, err
	}
	d := queueData{Pending: int(left.Pending), ForPerson: int(left.ForPerson), Paused: limits.Pause.On()}
	since := pgtype.Timestamptz{Time: now.Add(-Window), Valid: true}
	done, err := s.Q.ForecastQueueDone(ctx, store.ForecastQueueDoneParams{ProjectID: p.ID, Since: since})
	if err != nil {
		return nil, err
	}
	d.add(int(done.Done), done.Started, done.Latest)
	landed, err := s.Q.ForecastQueueLanded(ctx, store.ForecastQueueLandedParams{ProjectID: p.ID, Since: since})
	if err != nil {
		return nil, err
	}
	d.add(int(landed.Done), landed.Started, landed.Latest)
	switch _, err := s.Q.GetProjectHalt(ctx, p.ID); {
	case err == nil:
		d.Halted = true
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	return queueForecast(d, now), nil
}

// queueForecast aplica la regla a la cola. nil: no hay nada en ella ni se terminó nada.
func queueForecast(d queueData, now time.Time) *QueueForecast {
	if d.Pending+d.ForPerson+d.Done == 0 {
		return nil
	}
	out := &QueueForecast{Pending: d.Pending, ForPerson: d.ForPerson, Done: d.Done}
	waiting := ""
	if d.ForPerson > 0 {
		waiting = " Además, " + count(d.ForPerson, "espera", "esperan") + " a una persona."
	}
	if d.Pending == 0 {
		out.Summary = "Cola: no queda nada que el enjambre pueda terminar." + waiting
		return out
	}
	head := "Cola: " + count(d.Pending, "tarea por terminar", "tareas por terminar") + ". "
	// La primera tarea de la ventana pudo tomarse antes: lo de antes de la ventana no cuenta.
	from := d.Started
	if first := now.Add(-Window); from.Before(first) {
		from = first
	}
	span := now.Sub(from)
	why := ""
	switch {
	case d.Halted:
		why = "el enjambre está parado"
	case d.Paused:
		why = "el reparto de la cola está pausado"
	case d.Done < MinDone:
		why = fmt.Sprintf("hacen falta al menos %d tareas terminadas en las últimas 6 horas y hay %d", MinDone, d.Done)
	case now.Sub(d.Latest) > Quiet:
		why = "no se termina ninguna desde hace más de 2 horas"
	case span < MinSpan:
		why = "lo terminado abarca menos de 1 hora"
	}
	if why != "" {
		out.Summary = head + "Sin hora estimada: " + why + "." + waiting
		return out
	}
	rate := float64(d.Done) / span.Hours()
	out.Minutes, out.PerHour = int(span.Minutes()), math.Round(rate*10)/10
	pace := fmt.Sprintf("A %s por hora (%d terminadas en %s)", strings.Replace(strconv.FormatFloat(rate, 'f', 1, 64), ".", ",", 1), d.Done, took(span))
	hours := float64(d.Pending) / rate
	if hours > Horizon.Hours() {
		out.Summary = head + pace + " no se vacía en las próximas 48 horas." + waiting
		return out
	}
	at, left := ahead(now, hours)
	out.EmptyAt = &at
	out.Summary = head + pace + " se vaciaría hacia el " + stamp(at) + " (en " + took(left) + ")." + waiting
	return out
}

// send es lo que se declaró en un momento.
type send struct {
	at     time.Time
	tokens int64
}

// sendsOf junta por momento, del más viejo al más nuevo, las filas (que vienen al revés) de una cuenta, o de todas con nil.
func sendsOf(rows []store.ForecastSpendRow, account *uuid.UUID) []send {
	var out []send
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if account != nil && r.AccountID != *account {
			continue
		}
		if n := len(out); n > 0 && out[n-1].at.Equal(r.SentAt.Time) {
			out[n-1].tokens += r.Tokens
			continue
		}
		out = append(out, send{at: r.SentAt.Time, tokens: r.Tokens})
	}
	return out
}

// speed es el ritmo de unos envíos; why dice por qué no lo hay.
type speed struct {
	perHour float64
	sends   int
	span    time.Duration
	why     string
}

// speedOf reparte lo declarado después del primer envío entre lo que va de él a ahora: lo del primero se gastó antes.
func speedOf(sends []send, now time.Time) speed {
	v := speed{sends: len(sends)}
	if len(sends) < MinSends {
		v.why = fmt.Sprintf("hacen falta al menos %d envíos de gasto en momentos distintos de las últimas 6 horas y hay %d", MinSends, len(sends))
		return v
	}
	span := now.Sub(sends[0].at)
	var sum int64
	for _, x := range sends[1:] {
		sum += x.tokens
	}
	switch {
	case now.Sub(sends[len(sends)-1].at) > Quiet:
		v.why = "no se declara gasto desde hace más de 2 horas"
	case span < MinSpan:
		v.why = "los envíos abarcan menos de 1 hora"
	case sum <= 0:
		v.why = "los envíos no suman gasto"
	default:
		v.span, v.perHour = span, float64(sum)/span.Hours()
	}
	return v
}

// text es «a unos N tokens por hora (M envíos en X)».
func (v speed) text() string {
	return fmt.Sprintf("a unos %s tokens por hora (%d envíos en %s)", presupuesto.Count(int64(v.perHour)), v.sends, took(v.span))
}

func spendForecast(sends []send, now time.Time) *SpendForecast {
	v := speedOf(sends, now)
	out := &SpendForecast{Sends: v.sends}
	if v.why != "" {
		out.Summary = "Gasto declarado: sin ritmo, porque " + v.why + "."
		return out
	}
	out.Minutes, out.PerHour = int(v.span.Minutes()), int64(v.perHour)
	out.Summary = "Gasto declarado: " + v.text() + "."
	return out
}

func budgetForecast(st presupuesto.State, sends []send, now time.Time) BudgetForecast {
	out := BudgetForecast{Scope: "project", Period: st.Period, PeriodEnd: st.End, Remaining: st.Remaining(), Sends: len(sends)}
	who := "Presupuesto del proyecto"
	if st.Agent != nil {
		out.Scope, out.Agent = "agent", st.Handle
		who = "Presupuesto de " + st.Handle
	}
	who += " (" + presupuesto.PeriodName(st.Period) + "): "
	switch {
	case st.Stopped():
		out.State, out.Summary = Spent, who+"ya está frenado; lo levanta una persona."
		return out
	case out.Remaining == 0:
		out.State, out.Summary = Spent, who+"no queda nada en este periodo."
		return out
	}
	head := who + "quedan " + presupuesto.Count(out.Remaining) + " tokens. "
	v := speedOf(sends, now)
	if v.why != "" {
		out.State, out.Summary = Insufficient, head+"Sin hora estimada: "+v.why+"."
		return out
	}
	out.Minutes, out.PerHour = int(v.span.Minutes()), int64(v.perHour)
	hours := float64(out.Remaining) / v.perHour
	switch {
	case hours >= st.End.Sub(now).Hours():
		out.State = LastsPeriod
		out.Summary = head + "Gastando " + v.text() + " no se agota antes de renovarse, el " + stamp(st.End) + "."
	case hours > Horizon.Hours():
		out.State = Beyond
		out.Summary = head + "Gastando " + v.text() + " no se agota en las próximas 48 horas."
	default:
		at, left := ahead(now, hours)
		out.State, out.ExhaustedAt = Estimate, &at
		out.Summary = head + "Gastando " + v.text() + " se agotaría hacia el " + stamp(at) + " (en " + took(left) + ")."
	}
	return out
}

// sortBudgets deja primero el del proyecto y después los de agentes: los que antes se agotan, los ya agotados y el resto.
func sortBudgets(items []BudgetForecast) {
	rank := func(b BudgetForecast) int {
		switch {
		case b.Scope == "project":
			return 0
		case b.ExhaustedAt != nil:
			return 1
		case b.State == Spent:
			return 2
		}
		return 3
	}
	slices.SortStableFunc(items, func(a, b BudgetForecast) int {
		if n := cmp.Compare(rank(a), rank(b)); n != 0 {
			return n
		}
		if a.ExhaustedAt != nil && b.ExhaustedAt != nil {
			return a.ExhaustedAt.Compare(*b.ExhaustedAt)
		}
		return strings.Compare(a.Agent, b.Agent)
	})
}

// ahead es la hora, redondeada a diez minutos, a la que se llega en hours, y cuánto falta.
func ahead(now time.Time, hours float64) (time.Time, time.Duration) {
	left := time.Duration(hours * float64(time.Hour))
	return now.Add(left).Round(10 * time.Minute).UTC(), left
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" }

// took dice una duración como «2 h 40 min».
func took(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case m < 60:
		return strconv.Itoa(max(m, 1)) + " min"
	case m%60 == 0:
		return strconv.Itoa(m/60) + " h"
	}
	return strconv.Itoa(m/60) + " h " + strconv.Itoa(m%60) + " min"
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

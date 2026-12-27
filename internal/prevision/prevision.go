// Package prevision estima a qué hora se queda el enjambre sin trabajo o sin presupuesto
// (docs/diseno/PREVISION-DEL-ENJAMBRE.md). Es una regla de tres con el ritmo de las últimas horas sobre lo que jighub ya
// guarda: las tareas de la cola que se terminaron y el gasto que se declaró. Con pocos datos no da ninguna hora y dice por qué.
//
// Las frases salen de aquí, para que la web, la API, /mcp y jh digan lo mismo (la web, en el idioma de quien mira). Las horas van
// en UTC.
package prevision

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/presupuesto"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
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
const Note = "Es una estimación: supone que se sigue al ritmo de las últimas 6 horas, no cuenta lo que se añada a la cola y del gasto solo sabe lo declarado." // idioma: no (español para API, jh y MCP; la web usa NoteIn)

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
	summary textos.RevisionUnionFrase
}

// SpendForecast es el ritmo del gasto declarado.
type SpendForecast struct {
	Sends   int    `json:"sends"` // momentos distintos en que se declaró
	Minutes int    `json:"measured_minutes,omitempty"`
	PerHour int64  `json:"per_hour,omitempty"`
	Summary string `json:"summary"`
	summary textos.RevisionUnionFrase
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
	summary     textos.RevisionUnionFrase
}

// Lines son las frases, en el orden en que se enseñan, en español: lo que leen la API, /mcp y jh.
func (f *Forecast) Lines() []string {
	return f.LinesIn(idioma.Con(context.Background(), string(idioma.ES)))
}

// LinesIn son las mismas frases en el idioma de ctx.
func (f *Forecast) LinesIn(ctx context.Context) []string {
	if f == nil {
		return nil
	}
	var out []string
	if f.Queue != nil {
		out = append(out, textos.RevisionUnionEn(ctx, f.Queue.summary, f.Queue.Summary))
	}
	if f.Spend != nil {
		out = append(out, textos.RevisionUnionEn(ctx, f.Spend.summary, f.Spend.Summary))
	}
	for _, b := range f.Budgets {
		out = append(out, textos.RevisionUnionEn(ctx, b.summary, b.Summary))
	}
	if f.Omitted > 0 {
		out = append(out, textos.RevisionUnionPrevSinContar.T(ctx, idioma.Numero(ctx, f.Omitted)))
	}
	return out
}

// NoteIn es Note en el idioma de ctx.
func (f *Forecast) NoteIn(ctx context.Context) string {
	if f.Note != Note {
		return f.Note
	}
	return textos.RevisionUnionPrevNota.T(ctx)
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
	since := now.Add(-Window)
	var rows []store.ForecastSpendRow
	var states []presupuesto.State
	err := db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			if s.Issues != nil && !secciones.Off(p, secciones.Issues) {
				out.Queue, err = s.queue(ctx, p, cp, now)
			}
			return err
		},
		// Un día de margen a cada lado: el día lo pone la máquina que gasta, con su hora.
		func(ctx context.Context) (err error) {
			rows, err = s.Q.ForecastSpend(ctx, store.ForecastSpendParams{ProjectID: p.ID, Since: pgtype.Timestamptz{Time: since, Valid: true},
				SinceDay: pgtype.Date{Time: since.UTC().AddDate(0, 0, -1), Valid: true}, UntilDay: pgtype.Date{Time: now.UTC().AddDate(0, 0, 1), Valid: true},
				MaxRows: maxRows})
			return err
		},
		func(ctx context.Context) (err error) {
			if s.Budgets != nil {
				states, err = s.Budgets.List(ctx, p)
			}
			return err
		})
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		out.Spend = spendForecast(sendsOf(rows, nil), now)
	}
	if s.Budgets != nil {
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
	since := pgtype.Timestamptz{Time: now.Add(-Window), Valid: true}
	var left store.ForecastQueuePendingRow
	var done store.ForecastQueueDoneRow
	var landed store.ForecastQueueLandedRow
	var halted bool
	err = db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			left, err = s.Q.ForecastQueuePending(ctx, store.ForecastQueuePendingParams{ProjectID: p.ID, MaxTries: int32(limits.Tries)})
			return err
		},
		func(ctx context.Context) (err error) {
			done, err = s.Q.ForecastQueueDone(ctx, store.ForecastQueueDoneParams{ProjectID: p.ID, Since: since})
			return err
		},
		func(ctx context.Context) (err error) {
			landed, err = s.Q.ForecastQueueLanded(ctx, store.ForecastQueueLandedParams{ProjectID: p.ID, Since: since})
			return err
		},
		func(ctx context.Context) error {
			_, err := s.Q.GetProjectHalt(ctx, p.ID)
			halted = err == nil
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		})
	if err != nil {
		return nil, err
	}
	d := queueData{Pending: int(left.Pending), ForPerson: int(left.ForPerson), Paused: limits.Pause.On(), Halted: halted}
	d.add(int(done.Done), done.Started, done.Latest)
	d.add(int(landed.Done), landed.Started, landed.Latest)
	return queueForecast(d, now), nil
}

// queueForecast aplica la regla a la cola. nil: no hay nada en ella ni se terminó nada.
func queueForecast(d queueData, now time.Time) *QueueForecast {
	if d.Pending+d.ForPerson+d.Done == 0 {
		return nil
	}
	out := &QueueForecast{Pending: d.Pending, ForPerson: d.ForPerson, Done: d.Done}
	say := func(f textos.RevisionUnionFrase) *QueueForecast {
		out.summary = func(ctx context.Context) string {
			s := f(ctx)
			if d.ForPerson > 0 {
				s += textos.RevisionUnionPrevAdemas.T(ctx, d.ForPerson)
			}
			return s
		}
		out.Summary = out.summary.ES()
		return out
	}
	if d.Pending == 0 {
		return say(textos.RevisionUnionPrevColaNada.T)
	}
	head := func(ctx context.Context) string { return textos.RevisionUnionPrevColaTareas.T(ctx, d.Pending) }
	// La primera tarea de la ventana pudo tomarse antes: lo de antes de la ventana no cuenta.
	from := d.Started
	if first := now.Add(-Window); from.Before(first) {
		from = first
	}
	span := now.Sub(from)
	var why textos.RevisionUnionFrase
	switch {
	case d.Halted:
		why = textos.RevisionUnionPrevParado.T
	case d.Paused:
		why = textos.RevisionUnionPrevPausado.T
	case d.Done < MinDone:
		why = textos.RevisionUnion2(textos.RevisionUnionPrevPocasTareas, MinDone, d.Done)
	case now.Sub(d.Latest) > Quiet:
		why = textos.RevisionUnionPrevNingunaHace.T
	case span < MinSpan:
		why = textos.RevisionUnionPrevTerminadoPoco.T
	}
	if why != nil {
		return say(func(ctx context.Context) string { return head(ctx) + textos.RevisionUnionPrevSinHora.T(ctx, why(ctx)) })
	}
	rate := float64(d.Done) / span.Hours()
	out.Minutes, out.PerHour = int(span.Minutes()), math.Round(rate*10)/10
	pace := func(ctx context.Context) string {
		n := strconv.FormatFloat(rate, 'f', 1, 64)
		if idioma.Actual(ctx) == idioma.ES {
			n = strings.Replace(n, ".", ",", 1)
		}
		return head(ctx) + textos.RevisionUnionPrevRitmo.T(ctx, n, d.Done, took(span))
	}
	hours := float64(d.Pending) / rate
	if hours > Horizon.Hours() {
		return say(func(ctx context.Context) string { return pace(ctx) + textos.RevisionUnionPrevNoSeVacia.T(ctx) })
	}
	at, left := ahead(now, hours)
	out.EmptyAt = &at
	return say(func(ctx context.Context) string {
		return pace(ctx) + textos.RevisionUnionPrevSeVaciaria.T(ctx, stamp(at), took(left))
	})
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

// speed es el ritmo de unos envíos; why dice por qué no lo hay (reason es lo mismo, en el idioma que se pida).
type speed struct {
	perHour float64
	sends   int
	span    time.Duration
	why     string
	reason  textos.RevisionUnionFrase
}

// no anota por qué no hay ritmo.
func (v *speed) no(f textos.RevisionUnionFrase) { v.why, v.reason = f.ES(), f }

// speedOf reparte lo declarado después del primer envío entre lo que va de él a ahora: lo del primero se gastó antes.
func speedOf(sends []send, now time.Time) speed {
	v := speed{sends: len(sends)}
	if len(sends) < MinSends {
		v.no(textos.RevisionUnion2(textos.RevisionUnionPrevPocosEnvios, MinSends, len(sends)))
		return v
	}
	span := now.Sub(sends[0].at)
	var sum int64
	for _, x := range sends[1:] {
		sum += x.tokens
	}
	switch {
	case now.Sub(sends[len(sends)-1].at) > Quiet:
		v.no(textos.RevisionUnionPrevSinDeclarar.T)
	case span < MinSpan:
		v.no(textos.RevisionUnionPrevEnviosPoco.T)
	case sum <= 0:
		v.no(textos.RevisionUnionPrevEnviosCero.T)
	default:
		v.span, v.perHour = span, float64(sum)/span.Hours()
	}
	return v
}

// text es «a unos N tokens por hora (M envíos en X)».
func (v speed) text(ctx context.Context) string {
	n := int64(v.perHour)
	return textos.RevisionUnionPrevAUnos.T(ctx, textos.RevisionUnionCifra(ctx, n, presupuesto.Count(n)), v.sends, took(v.span))
}

func spendForecast(sends []send, now time.Time) *SpendForecast {
	v := speedOf(sends, now)
	out := &SpendForecast{Sends: v.sends}
	if v.why != "" {
		out.summary = func(ctx context.Context) string { return textos.RevisionUnionPrevGastoSinRitmo.T(ctx, v.reason(ctx)) }
	} else {
		out.Minutes, out.PerHour = int(v.span.Minutes()), int64(v.perHour)
		out.summary = func(ctx context.Context) string { return textos.RevisionUnionPrevGasto.T(ctx, v.text(ctx)) }
	}
	out.Summary = out.summary.ES()
	return out
}

func budgetForecast(st presupuesto.State, sends []send, now time.Time) BudgetForecast {
	out := BudgetForecast{Scope: "project", Period: st.Period, PeriodEnd: st.End, Remaining: st.Remaining(), Sends: len(sends)}
	if st.Agent != nil {
		out.Scope, out.Agent = "agent", st.Handle
	}
	who := func(ctx context.Context) string {
		name := textos.RevisionUnionPrevPresProyecto.T(ctx)
		if st.Agent != nil {
			name = textos.RevisionUnionPrevPresDe.T(ctx, st.Handle)
		}
		return textos.RevisionUnionPrevQuien.T(ctx, name, textos.RevisionUnionPeriodo(ctx, st.Period))
	}
	say := func(state string, f textos.RevisionUnionFrase) BudgetForecast {
		out.State, out.summary = state, f
		out.Summary = f.ES()
		return out
	}
	remaining := out.Remaining
	switch {
	case st.Stopped():
		return say(Spent, func(ctx context.Context) string { return who(ctx) + textos.RevisionUnionPrevFrenado.T(ctx) })
	case remaining == 0:
		return say(Spent, func(ctx context.Context) string { return who(ctx) + textos.RevisionUnionPrevNada.T(ctx) })
	}
	head := func(ctx context.Context) string {
		return who(ctx) + textos.RevisionUnionPrevQuedan.T(ctx, textos.RevisionUnionCifra(ctx, remaining, presupuesto.Count(remaining)))
	}
	v := speedOf(sends, now)
	if v.why != "" {
		return say(Insufficient, func(ctx context.Context) string {
			return head(ctx) + textos.RevisionUnionPrevSinHora.T(ctx, v.reason(ctx))
		})
	}
	out.Minutes, out.PerHour = int(v.span.Minutes()), int64(v.perHour)
	hours := float64(remaining) / v.perHour
	switch {
	case hours >= st.End.Sub(now).Hours():
		return say(LastsPeriod, func(ctx context.Context) string {
			return head(ctx) + textos.RevisionUnionPrevDura.T(ctx, v.text(ctx), stamp(st.End))
		})
	case hours > Horizon.Hours():
		return say(Beyond, func(ctx context.Context) string { return head(ctx) + textos.RevisionUnionPrevLejos.T(ctx, v.text(ctx)) })
	}
	at, left := ahead(now, hours)
	out.ExhaustedAt = &at
	return say(Estimate, func(ctx context.Context) string {
		return head(ctx) + textos.RevisionUnionPrevSeAgotaria.T(ctx, v.text(ctx), stamp(at), took(left))
	})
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

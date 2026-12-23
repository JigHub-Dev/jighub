package prevision

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/presupuesto"
	"jighub/internal/store"
)

var now = time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return now.Add(-d) }

func TestColaConDatos(t *testing.T) {
	// 10 terminadas en 2 h: 5 por hora; quedan 15, tres horas más.
	q := queueForecast(queueData{Pending: 15, ForPerson: 2, Done: 10, Started: ago(2 * time.Hour), Latest: ago(10 * time.Minute)}, now)
	if q.EmptyAt == nil || !q.EmptyAt.Equal(now.Add(3*time.Hour)) || q.PerHour != 5 || q.Minutes != 120 {
		t.Fatalf("estimación: %+v", q)
	}
	for _, s := range []string{"15 tareas", "10 terminadas en 2 h", "2026-12-23 09:00 UTC", "(en 3 h)", "2 esperan a una persona"} {
		if !strings.Contains(q.Summary, s) {
			t.Errorf("falta %q en %q", s, q.Summary)
		}
	}
	// Lo tomado antes de la ventana no alarga lo medido.
	q = queueForecast(queueData{Pending: 6, Done: 6, Started: ago(20 * time.Hour), Latest: ago(time.Minute)}, now)
	if q.Minutes != 360 || q.PerHour != 1 {
		t.Errorf("recortado a la ventana: %+v", q)
	}
}

func TestColaSinHora(t *testing.T) {
	ok := queueData{Pending: 4, Done: 8, Started: ago(3 * time.Hour), Latest: ago(time.Minute)}
	for why, change := range map[string]func(*queueData){
		"al menos 5":        func(d *queueData) { d.Done = 4 },
		"más de 2 horas":    func(d *queueData) { d.Latest = ago(3 * time.Hour) },
		"menos de 1 hora":   func(d *queueData) { d.Started = ago(20 * time.Minute) },
		"está parado":       func(d *queueData) { d.Halted = true },
		"está pausado":      func(d *queueData) { d.Paused = true },
		"próximas 48 horas": func(d *queueData) { d.Pending = 1000 },
	} {
		d := ok
		change(&d)
		if q := queueForecast(d, now); q.EmptyAt != nil || !strings.Contains(q.Summary, why) {
			t.Errorf("%s: %+v", why, q)
		}
	}
	if q := queueForecast(queueData{}, now); q != nil {
		t.Errorf("sin cola no se dice nada: %+v", q)
	}
	if q := queueForecast(queueData{ForPerson: 1}, now); q.EmptyAt != nil || !strings.Contains(q.Summary, "no queda nada") {
		t.Errorf("solo lo de una persona: %+v", q)
	}
}

func TestRitmoDelGasto(t *testing.T) {
	// Lo del primer envío se gastó antes de él: 200 + 200 en 2 h son 200 por hora.
	sends := []send{{ago(2 * time.Hour), 999_999}, {ago(time.Hour), 200}, {ago(0), 200}}
	if v := speedOf(sends, now); v.why != "" || v.perHour != 200 {
		t.Fatalf("ritmo: %+v", v)
	}
	for why, s := range map[string][]send{
		"al menos 3":      sends[1:],
		"más de 2 horas":  {{ago(5 * time.Hour), 1}, {ago(4 * time.Hour), 1}, {ago(3 * time.Hour), 1}},
		"menos de 1 hora": {{ago(30 * time.Minute), 1}, {ago(20 * time.Minute), 1}, {ago(10 * time.Minute), 1}},
		"no suman":        {{ago(2 * time.Hour), 5}, {ago(time.Hour), 0}, {ago(0), 0}},
	} {
		if v := speedOf(s, now); v.perHour != 0 || !strings.Contains(v.why, why) {
			t.Errorf("%s: %+v", why, v)
		}
	}
}

func TestEnviosPorCuenta(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	row := func(account uuid.UUID, d time.Duration, n int64) store.ForecastSpendRow {
		return store.ForecastSpendRow{AccountID: account, SentAt: pgtype.Timestamptz{Time: ago(d), Valid: true}, Tokens: n}
	}
	rows := []store.ForecastSpendRow{row(a, 0, 1), row(b, 0, 2), row(a, time.Hour, 4)} // del más nuevo al más viejo
	if all := sendsOf(rows, nil); len(all) != 2 || all[0].tokens != 4 || all[1].tokens != 3 {
		t.Errorf("todas: %+v", all)
	}
	if only := sendsOf(rows, &b); len(only) != 1 || only[0].tokens != 2 {
		t.Errorf("una: %+v", only)
	}
}

func TestPresupuesto(t *testing.T) {
	sends := []send{{ago(2 * time.Hour), 100}, {ago(time.Hour), 100}, {ago(0), 100}} // 100 por hora
	state := func(tokens, used int64, end time.Time) presupuesto.State {
		return presupuesto.State{Period: presupuesto.Day, Tokens: tokens, Used: used, End: end}
	}
	day := now.Add(18 * time.Hour)
	b := budgetForecast(state(1000, 500, day), sends, now)
	if b.State != Estimate || b.ExhaustedAt == nil || !b.ExhaustedAt.Equal(now.Add(5*time.Hour)) {
		t.Fatalf("estimación: %+v", b)
	}
	if b := budgetForecast(state(100_000, 0, day), sends, now); b.State != LastsPeriod || b.ExhaustedAt != nil {
		t.Errorf("se renueva antes: %+v", b)
	}
	if b := budgetForecast(state(10_000, 0, now.Add(400*time.Hour)), sends, now); b.State != Beyond || b.ExhaustedAt != nil {
		t.Errorf("demasiado lejos: %+v", b)
	}
	if b := budgetForecast(state(1000, 500, day), sends[:1], now); b.State != Insufficient || b.ExhaustedAt != nil || b.Remaining != 500 {
		t.Errorf("pocos datos: %+v", b)
	}
	stopped := state(1000, 1000, day)
	stopped.StoppedAt = ago(time.Minute)
	if b := budgetForecast(stopped, sends, now); b.State != Spent || !strings.Contains(b.Summary, "frenado") {
		t.Errorf("frenado: %+v", b)
	}
}

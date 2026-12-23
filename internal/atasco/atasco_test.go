package atasco

import (
	"strings"
	"testing"
	"time"
)

func kindsOf(found []Finding) string {
	var out []string
	for _, f := range found {
		out = append(out, f.Kind)
	}
	return strings.Join(out, " ")
}

func TestJudge(t *testing.T) {
	now := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	busy := Work{Busy: true, Since: ago(5 * time.Hour), LastEntry: ago(3 * time.Hour), Queued: 4, Agents: []string{"bot"}}
	all := Facts{
		Work:     busy,
		Incident: &Incident{ID: 7, Since: ago(2 * time.Hour), Summary: "falla TestLogin"},
		Hour:     Hour{Lands: 8, Reverts: 3, Since: ago(time.Minute)},
		Files:    []FileStreak{{Path: "a.go", Count: 3, Since: ago(time.Hour), Agents: []string{"bot"}}},
		Issues:   []IssueStreak{{Number: 12, Tries: 3, Exhausted: true}},
	}
	found := Judge(now, Defaults(), all, nil)
	if got := kindsOf(found); got != "no_land red reverts file issue" {
		t.Fatalf("con todo atascado: %q", got)
	}
	if !found[4].Quiet || found[4].Subject != "#12" {
		t.Errorf("un issue que la cola ya dio por agotado se enseña sin volver a avisar: %+v", found[4])
	}
	if found[0].Title != "No entra nada desde hace 3 h" || !strings.Contains(found[0].Detail, "4 issues en la cola de agentes") {
		t.Errorf("sin entrar: %+v", found[0])
	}
	if got := Judge(now, Settings{}, all, nil); len(got) != 0 {
		t.Errorf("todo apagado no dice nada: %v", got)
	}

	for name, f := range map[string]Facts{
		"acaba de entrar algo":      {Work: Work{Busy: true, Since: ago(5 * time.Hour), LastEntry: ago(time.Minute)}},
		"llevan poco trabajando":    {Work: Work{Busy: true, Since: ago(time.Minute), LastEntry: ago(48 * time.Hour)}},
		"sin trabajo o sin agentes": {Work: Work{Since: ago(5 * time.Hour), LastEntry: ago(5 * time.Hour)}},
		"rojo reciente":             {Incident: &Incident{ID: 1, Since: ago(10 * time.Minute)}},
		"dos reversiones no dicen":  {Hour: Hour{Lands: 2, Reverts: 2}},
		"proporción justa, no pasa": {Hour: Hour{Lands: 10, Reverts: 3}},
		"dos choques":               {Files: []FileStreak{{Path: "a.go", Count: 2}}},
		"lo que no se pudo leer":    {Work: busy, Unknown: map[string]bool{NoLand: true}},
	} {
		if got := Judge(now, Defaults(), f, nil); len(got) != 0 {
			t.Errorf("%s: %q", name, kindsOf(got))
		}
	}
	// Una vez abierta, la proporción se mantiene con menos de tres mientras siga por encima.
	if got := Judge(now, Defaults(), Facts{Hour: Hour{Lands: 2, Reverts: 2}}, map[string]bool{Reverts: true}); kindsOf(got) != "reverts" {
		t.Errorf("abierta: %q", kindsOf(got))
	}
}

// Una tarea que ninguna máquina toma avisa pasado el margen, y dice si hay alguna conectada.
func TestJudgeRunnerWait(t *testing.T) {
	now := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	q := RunnerQueue{Count: 2, Since: now.Add(-90 * time.Minute), Task: "desplegar", Tx: 12, Asked: true}
	found := Judge(now, Defaults(), Facts{Runners: &q}, nil)
	if len(found) != 1 || found[0].Kind != RunnerWait || found[0].Title != "2 tareas esperando máquina desde hace 1 h 30 min" {
		t.Fatalf("sin máquina: %+v", found)
	}
	if !strings.Contains(found[0].Detail, "«desplegar», sobre @12") || !strings.Contains(found[0].Detail, "No hay ninguna máquina") {
		t.Errorf("detalle: %q", found[0].Detail)
	}
	q.Connected = 1
	if d := Judge(now, Defaults(), Facts{Runners: &q}, nil)[0].Detail; !strings.Contains(d, "Hay 1 máquina conectada") {
		t.Errorf("con una conectada: %q", d)
	}
	q.Since = now.Add(-10 * time.Minute)
	if got := Judge(now, Defaults(), Facts{Runners: &q}, nil); len(got) != 0 {
		t.Errorf("lleva poco: %q", kindsOf(got))
	}
	if (Settings{RunnerMinutes: MaxRunnerMinutes + 1}).Validate() == nil {
		t.Error("pasadas 23 horas no tiene sentido: la ejecución caduca a las 24")
	}
}

func TestSettingsValidate(t *testing.T) {
	for _, s := range []Settings{Defaults(), {}, {NoLandMinutes: MinMinutes, RedMinutes: MaxMinutes, RevertPercent: 100, Repeat: MaxRepeat}} {
		if err := s.Validate(); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	for _, s := range []Settings{{NoLandMinutes: 5}, {RedMinutes: MaxMinutes + 1}, {RevertPercent: 101}, {Repeat: 1}, {NoLandMinutes: -1}} {
		if s.Validate() == nil {
			t.Errorf("%+v debía rechazarse", s)
		}
	}
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{25 * time.Minute: "25 min", 2 * time.Hour: "2 h", 125 * time.Minute: "2 h 5 min", 76 * time.Hour: "3 días 4 h"} {
		if got := Span(d); got != want {
			t.Errorf("%s: %q, quería %q", d, got, want)
		}
	}
}

package webhooks_test

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"jighub/internal/webhooks"
)

// Con la cola llena la prueba se rechaza (no se dice «enviada»), no gasta cupo, y lo que se descarta queda en el registro.
func TestColaLlenaRechazaLaPruebaYLoRegistra(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))

	e := setup(t)
	e.s.Inline = false
	e.s.SetEnqueuer(&fakeQueue{priorities: map[int]int{}})
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}, nil, webhooks.Input{Name: "p", URL: "https://example.com/x", Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	for range webhooks.MaxPendingPerHook {
		e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Actor: "ana"})
	}
	if strings.Contains(log.String(), "cola llena") {
		t.Fatal("con sitio no se descarta nada")
	}
	// Más veces que el cupo del minuto: si gastaran cupo, la última diría otra cosa.
	for i := range webhooks.MaxManualPerMinute + 1 {
		if _, err := e.s.SendPing(e.ctx, h.ID, e.org, &e.p, "ana"); !errors.Is(err, webhooks.ErrQueueFull) {
			t.Fatalf("prueba %d con la cola llena: %v", i, err)
		}
	}
	list, _, err := e.s.Deliveries(e.ctx, h.ID, webhooks.Cursor{}, 1)
	if err != nil || len(list) != 1 || list[0].State != "pending" {
		t.Fatalf("la prueba rechazada no se guarda: %+v %v", list, err)
	}
	if _, err := e.s.Redeliver(e.ctx, list[0].ID); !errors.Is(err, webhooks.ErrQueueFull) {
		t.Fatalf("reenvío con la cola llena: %v", err)
	}
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Actor: "ana"})
	if !strings.Contains(log.String(), "cola llena, la entrega no sale") {
		t.Fatalf("sin registro: %s", log.String())
	}
}

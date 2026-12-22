package webhooks_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/webhooks"
)

// Pruebas y reenvíos comparten un cupo por webhook y minuto; el de otro webhook no se toca.
func TestCupoDePingYReenvio(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	in := webhooks.Input{Name: "p", URL: r.srv.URL, Events: []string{"*"}}
	h, _, _ := e.s.Create(e.ctx, sc, nil, in)
	other, _, _ := e.s.Create(e.ctx, sc, nil, in)
	var first webhooks.Delivery
	for i := range webhooks.MaxManualPerMinute - 1 {
		d, err := e.s.SendPing(e.ctx, h.ID, e.org, &e.p, "ana")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = d
		}
	}
	if _, err := e.s.Redeliver(e.ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SendPing(e.ctx, h.ID, e.org, &e.p, "ana"); !errors.Is(err, webhooks.ErrTooMany) {
		t.Fatalf("ping 11: %v", err)
	}
	if _, err := e.s.Redeliver(e.ctx, first.ID); !errors.Is(err, webhooks.ErrTooMany) {
		t.Fatalf("reenvío 12: %v", err)
	}
	if _, err := e.s.SendPing(e.ctx, other.ID, e.org, &e.p, "ana"); err != nil {
		t.Fatalf("otro webhook: %v", err)
	}
	if n := r.count(); n != webhooks.MaxManualPerMinute+1 {
		t.Fatalf("salieron %d peticiones", n)
	}

	// Y entre todos los de la organización, MaxManualPerOrgMinute.
	sent := r.count()
	for range 3 {
		extra, _, _ := e.s.Create(e.ctx, sc, nil, in)
		for range webhooks.MaxManualPerMinute {
			if _, err := e.s.SendPing(e.ctx, extra.ID, e.org, &e.p, "ana"); err != nil && !errors.Is(err, webhooks.ErrTooMany) {
				t.Fatal(err)
			}
		}
	}
	if total := r.count(); total != webhooks.MaxManualPerOrgMinute {
		t.Fatalf("la organización mandó %d (antes %d)", total, sent)
	}
}

type fakeQueue struct{ priorities map[int]int }

func (f *fakeQueue) Enqueue(_ context.Context, _ uuid.UUID, priority int) error {
	f.priorities[priority]++
	return nil
}

// Por encima del tope, lo emitido queda fallido con «cola llena» y no se encola; lo atrasado baja de prioridad.
func TestTopeDePendientes(t *testing.T) {
	e := setup(t)
	e.s.Inline = false
	q := &fakeQueue{priorities: map[int]int{}}
	e.s.SetEnqueuer(q)
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	in := webhooks.Input{Name: "p", URL: "https://example.com/x", Events: []string{"*"}}
	hook := func() webhooks.Hook {
		h, _, err := e.s.Create(e.ctx, sc, nil, in)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	emit := func(n int) {
		for range n {
			e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Actor: "ana"})
		}
	}
	queued := func() (n int) {
		for _, c := range q.priorities {
			n += c
		}
		return n
	}
	first := hook()
	emit(webhooks.MaxPendingPerHook + 1)
	if queued() != webhooks.MaxPendingPerHook || q.priorities[1] != 10 || q.priorities[2] != 90 || q.priorities[3] != 400 {
		t.Fatalf("tope del webhook: %d encoladas %v", queued(), q.priorities)
	}
	list, _, err := e.s.Deliveries(e.ctx, first.ID, webhooks.Cursor{}, 1)
	if err != nil || len(list) != 1 || list[0].State != "failed" || !strings.HasPrefix(list[0].Error, "cola llena") || list[0].Attempts != 0 {
		t.Fatalf("la que no cupo: %+v %v", list, err)
	}
	hook()
	hook()
	emit(251) // el primero ya está lleno; los otros dos llenan la organización
	if queued() != webhooks.MaxPendingPerOrg || q.priorities[4] == 0 {
		t.Fatalf("tope de la organización: %d encoladas %v", queued(), q.priorities)
	}

	// Lo de un webhook pausado se cierra sin turno; lo de uno borrado no deja nada que hacer.
	list, _, _ = e.s.Deliveries(e.ctx, first.ID, webhooks.Cursor{}, 1)
	if turn, found, err := e.s.TurnOf(e.ctx, list[0].ID); err != nil || !found || !turn.Sends || turn.Org != e.org.ID || turn.Owner != e.org.ID {
		t.Fatalf("turno: %+v %v %v", turn, found, err)
	}
	if _, err := e.s.SetActive(e.ctx, first.ID, false); err != nil {
		t.Fatal(err)
	}
	if turn, found, err := e.s.TurnOf(e.ctx, list[0].ID); err != nil || !found || turn.Sends {
		t.Fatalf("pausado: %+v %v %v", turn, found, err)
	}
	if err := e.s.Delete(e.ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, found, err := e.s.TurnOf(e.ctx, list[0].ID); err != nil || found {
		t.Fatalf("borrado: %v %v", found, err)
	}
}

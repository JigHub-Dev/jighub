package deployments_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/deployments"
)

func TestVariosVistosBuenos(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", NeedsApproval: true, ApprovalsRequired: 2})
	dev := e.user(t, "dani", "contributor")
	ana, ben := e.user(t, "ana", "maintainer"), e.user(t, "ben", "maintainer")
	d := e.request(t, who(dev), "produccion", 3)
	d, err := e.svc.Decide(e.ctx, e.p, who(ana), d.ID, true, "", 0)
	if err != nil || d.State != deployments.StateRequested || d.Approvals != 1 || d.Required != 2 {
		t.Fatalf("primer visto bueno: %v %+v", err, d)
	}
	_, err = e.svc.Decide(e.ctx, e.p, who(ana), d.ID, true, "", 0)
	wantKind(t, "la misma persona dos veces", err, deployments.KindForbidden, "already_approved")
	d, err = e.svc.Decide(e.ctx, e.p, who(ben), d.ID, true, "vale", 0)
	if err != nil || d.State != deployments.StateAuthorized || d.DecidedBy != "ben" {
		t.Fatalf("segundo visto bueno: %v %+v", err, d)
	}
	list, next, err := e.svc.Decisions(e.ctx, e.p, nil, 0, 10)
	if err != nil || next != 0 || len(list) != 2 {
		t.Fatalf("historial: %v %d %+v", err, next, list)
	}
	if list[0].By != "ben" || list[0].Kind != deployments.DecisionApprove || !strings.Contains(list[0].Note, "2 de 2") || list[1].By != "ana" {
		t.Errorf("historial: %+v", list)
	}
	var csv strings.Builder
	if err := deployments.WriteDecisionsCSV(&csv, list); err != nil || strings.Count(csv.String(), "\n") != 3 || !strings.Contains(csv.String(), "visto bueno") {
		t.Errorf("csv: %v %q", err, csv.String())
	}
	_, _, err = e.svc.SaveEnvironment(e.ctx, e.p, who(e.owner), deployments.EnvironmentInput{Name: "malo", ApprovalsRequired: deployments.MaxApprovals + 1})
	wantKind(t, "demasiados vistos buenos", err, deployments.KindInvalid, "invalid")
}

func TestUnoALaVez(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", OneAtATime: true})
	first := e.request(t, who(e.owner), "produccion", 2)
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), first.ID, deployments.StateRunning, "", ""); err != nil {
		t.Fatal(err)
	}
	second := e.request(t, who(e.owner), "produccion", 3)
	if !second.Waiting {
		t.Errorf("con uno en curso, el nuevo espera: %+v", second)
	}
	_, err := e.svc.SetState(e.ctx, e.p, who(e.owner), second.ID, deployments.StateRunning, "", "")
	wantKind(t, "dos a la vez", err, deployments.KindConflict, "waiting")

	third := e.request(t, who(e.owner), "produccion", 4)
	got, err := e.svc.Get(e.ctx, e.p, second.ID)
	if err != nil || got.State != deployments.StateCancelled || !strings.Contains(got.OutcomeNote, "@4") {
		t.Fatalf("el que esperaba queda sustituido: %v %+v", err, got)
	}
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), first.ID, deployments.StateOK, "", ""); err != nil {
		t.Fatal(err)
	}
	e.actions = nil
	if err := e.svc.Tick(e.ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.actions, deployments.ActionReady) {
		t.Errorf("sin aviso de que el siguiente ya puede: %v", e.actions)
	}
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), third.ID, deployments.StateRunning, "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestPedidoSinDecidir(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", NeedsApproval: true, ExpireHours: 48})
	dev := e.user(t, "dani", "contributor")
	d := e.request(t, who(dev), "produccion", 3)
	age := func(hours int) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, `UPDATE deployments SET created_at = now() - make_interval(hours => $2), reminded_at = NULL WHERE id = $1`, d.ID, hours); err != nil {
			t.Fatal(err)
		}
	}
	tick := func() []string {
		t.Helper()
		e.actions = nil
		if err := e.svc.Tick(e.ctx); err != nil {
			t.Fatal(err)
		}
		return e.actions
	}
	if got := tick(); len(got) != 0 {
		t.Errorf("recién pedido: %v", got)
	}
	age(25)
	if got := tick(); !slices.Equal(got, []string{deployments.ActionReminder}) {
		t.Errorf("a las 25 horas: %v", got)
	}
	e.actions = nil
	if err := e.svc.Tick(e.ctx); err != nil || len(e.actions) != 0 {
		t.Errorf("no se recuerda dos veces seguidas: %v %v", err, e.actions)
	}
	age(49)
	if got := tick(); !slices.Equal(got, []string{deployments.ActionStatus}) {
		t.Errorf("caducado: %v", got)
	}
	got, err := e.svc.Get(e.ctx, e.p, d.ID)
	if err != nil || got.State != deployments.StateCancelled || !strings.Contains(got.OutcomeNote, "Caducó") {
		t.Fatalf("caducado: %v %+v", err, got)
	}
	list, _, err := e.svc.Decisions(e.ctx, e.p, nil, 0, 10)
	if err != nil || len(list) != 1 || list[0].Kind != deployments.DecisionExpire || list[0].By != "jighub" {
		t.Errorf("historial: %v %+v", err, list)
	}
}

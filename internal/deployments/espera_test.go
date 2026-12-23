package deployments_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/store"
)

func TestEsperaProgramada(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", WaitMinutes: 30})
	d := e.request(t, who(e.owner), "produccion", 3)
	if d.State != deployments.StateAuthorized || !d.Waiting || d.NotBefore.Before(time.Now().Add(25*time.Minute)) {
		t.Fatalf("pedido con espera: %+v", d)
	}
	for _, to := range []string{deployments.StateRunning, deployments.StateOK} {
		_, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, to, "", "")
		wantKind(t, "empezar antes de tiempo ("+to+")", err, deployments.KindConflict, "waiting")
	}
	if err := e.svc.Release(e.ctx); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(e.actions, deployments.ActionReady) {
		t.Fatal("se soltó antes de tiempo")
	}

	// Saltar la espera: una persona que ajusta el proyecto, con motivo; ni un token ni quien solo despliega.
	_, err := e.svc.Skip(e.ctx, e.p, withToken(e.owner, e.owner, authz.ProjectRead, authz.ProjectSettings), d.ID, "urge")
	wantKind(t, "con un token", err, deployments.KindForbidden, "approve_on_web")
	dev := e.user(t, "dani", "contributor")
	_, err = e.svc.Skip(e.ctx, e.p, who(dev), d.ID, "urge")
	wantKind(t, "sin ajustar el proyecto", err, deployments.KindForbidden, "forbidden")
	_, err = e.svc.Skip(e.ctx, e.p, who(e.owner), d.ID, " ")
	wantKind(t, "sin motivo", err, deployments.KindInvalid, "invalid")
	skipped, err := e.svc.Skip(e.ctx, e.p, who(e.owner), d.ID, "arreglo urgente")
	if err != nil || skipped.SkippedBy != "olga" {
		t.Fatalf("saltar: %v %+v", err, skipped)
	}
	if !slices.Contains(e.actions, deployments.ActionReady) {
		t.Errorf("sin aviso de que ya puede: %v", e.actions)
	}
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateOK, "", ""); err != nil {
		t.Fatalf("tras saltar la espera: %v", err)
	}
}

func TestLaVueltaAtrasNoEspera(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "produccion"})
	for _, tx := range []uint64{2, 3} {
		d := e.request(t, who(e.owner), "produccion", tx)
		if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateOK, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", WaitMinutes: 60})
	back, err := e.svc.Rollback(e.ctx, e.p, who(e.owner), "produccion")
	if err != nil || back.Waiting || !back.NotBefore.IsZero() {
		t.Fatalf("vuelta atrás: %v %+v", err, back)
	}
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), back.ID, deployments.StateOK, "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestVentanaYCongelacion(t *testing.T) {
	e := setup(t)
	frozen := true
	e.svc.Frozen = func(context.Context, store.Project) (string, time.Time, error) {
		if frozen {
			return "cierre de mes", time.Now().Add(time.Hour), nil
		}
		return "", time.Time{}, nil
	}
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", RespectsFreeze: true})
	d := e.request(t, who(e.owner), "produccion", 3)
	_, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateRunning, "", "")
	wantKind(t, "congelado", err, deployments.KindConflict, "waiting")
	if !strings.Contains(err.Error(), "cierre de mes") {
		t.Errorf("sin el motivo de la congelación: %v", err)
	}
	frozen = false
	if err := e.svc.Release(e.ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Release(e.ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(slices.DeleteFunc(slices.Clone(e.actions), func(a string) bool { return a != deployments.ActionReady })); n != 1 {
		t.Errorf("un aviso de que ya puede, no %d: %v", n, e.actions)
	}

	// Una ventana que no incluye ni hoy ni ayer está cerrada ahora.
	openDay := (time.Now().UTC().Weekday() + 3) % 7
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", WindowDays: []time.Weekday{openDay}, WindowFrom: "09:00", WindowTo: "17:00", WindowZone: "UTC"})
	w := e.request(t, who(e.owner), "pruebas", 3)
	_, err = e.svc.SetState(e.ctx, e.p, who(e.owner), w.ID, deployments.StateRunning, "", "")
	wantKind(t, "fuera de la ventana", err, deployments.KindConflict, "waiting")
	h, err := e.svc.HoldOf(e.ctx, e.p, w)
	if err != nil || h == nil || h.Until.IsZero() || h.Until.Weekday() != openDay {
		t.Errorf("cuándo podrá: %v %+v", err, h)
	}

	for _, bad := range []deployments.EnvironmentInput{
		{Name: "malo", WaitMinutes: -1},
		{Name: "malo", WaitMinutes: deployments.MaxWaitMinutes + 1},
		{Name: "malo", WindowDays: []time.Weekday{time.Monday}, WindowFrom: "9", WindowTo: "17:00", WindowZone: "UTC"},
		{Name: "malo", WindowDays: []time.Weekday{time.Monday}, WindowFrom: "09:00", WindowTo: "17:00", WindowZone: "Marte/Olimpo"},
	} {
		_, _, err := e.svc.SaveEnvironment(e.ctx, e.p, who(e.owner), bad)
		wantKind(t, "entorno mal puesto", err, deployments.KindInvalid, "invalid")
	}
}

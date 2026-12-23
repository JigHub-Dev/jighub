package deployments_test

import (
	"testing"

	"jighub/internal/deployments"
)

func TestLoQueSeQuedaEnCursoCaeSolo(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", RunTimeoutMinutes: 30, OneAtATime: true})
	d := e.request(t, who(e.owner), "produccion", 3)
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateRunning, "", ""); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		t.Helper()
		if err := e.svc.TimeOut(e.ctx); err != nil {
			t.Fatal(err)
		}
		got, err := e.svc.Get(e.ctx, e.p, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.State
	}
	if got := state(); got != deployments.StateRunning {
		t.Fatalf("antes del límite: %s", got)
	}
	if _, err := e.pool.Exec(e.ctx, "UPDATE deployments SET started_at = now() - interval '31 minutes' WHERE id = $1", d.ID); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != deployments.StateFailed {
		t.Fatalf("pasado el límite: %s", got)
	}
	_, _, err := e.svc.SaveEnvironment(e.ctx, e.p, who(e.owner), deployments.EnvironmentInput{Name: "malo", RunTimeoutMinutes: -1})
	wantKind(t, "límite negativo", err, deployments.KindInvalid, "invalid")
}

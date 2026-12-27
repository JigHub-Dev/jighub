package web_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

// La tarjeta dice rojo como Verificación: no si @verde ya cubre la corrida que falló, sí si no la cubre. La del proyecto y la de
// la organización.
func TestTarjetaRojaSoloSiVerdeNoLaDejoAtras(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := publicJig(t, e)
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.RecordVerifyRun(ctx, store.RecordVerifyRunParams{ProjectID: p.ID, RunMs: 1000, Ok: false, Scope: "full", Tip: 5}); err != nil {
		t.Fatal(err)
	}
	red := func() (project, orgCard bool) {
		t.Helper()
		e.srv.ClearCacheForTest()
		project, orgCard, err := e.srv.RedCardsForTest(ctx, org, p)
		if err != nil {
			t.Fatal(err)
		}
		return project, orgCard
	}
	if project, o := red(); !project || !o {
		t.Fatalf("sin @verde la roja vale: proyecto %v, organización %v", project, o)
	}
	now := func(green int64) {
		t.Helper()
		if _, err := e.pool(t).Exec(ctx, `INSERT INTO project_now (project_id, red, green, tip, busy, idle, approvals, held, read_at)
			VALUES ($1, false, $2, 6, 0, 0, 0, 0, now()) ON CONFLICT (project_id) DO UPDATE SET green = EXCLUDED.green`, p.ID, green); err != nil {
			t.Fatal(err)
		}
	}
	now(4)
	if project, o := red(); !project || !o {
		t.Errorf("@verde por debajo, la roja sigue: proyecto %v, organización %v", project, o)
	}
	now(6)
	if project, o := red(); project || o {
		t.Errorf("roja ya superada: proyecto %v, organización %v", project, o)
	}
}

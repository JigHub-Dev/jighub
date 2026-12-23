package automations_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/automations"
)

// Una regla encendida que la pasada se salta dice por qué, sin apagarse.
func TestUnaReglaQueNoActuaDicePorQue(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.create(t, automations.Input{Trigger: automations.TriggerOpened, Action: automations.ActionLabel, AddLabel: "fallo"})
	espera := func() string {
		t.Helper()
		list, err := e.svc.List(ctx, authz.ActorOf(e.ana), e.cp)
		if err != nil || len(list) != 1 || !list[0].Enabled {
			t.Fatalf("lista: %v %v", list, err)
		}
		return list[0].Hold
	}
	if h := espera(); h != "" {
		t.Fatalf("sin nada que lo impida: %q", h)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE projects SET issues_off = true WHERE id = $1`, e.p.ID); err != nil {
		t.Fatal(err)
	}
	if h := espera(); h != automations.HoldIssuesOff || automations.HoldText(h) == "" {
		t.Fatalf("issues apagados: %q", h)
	}
}

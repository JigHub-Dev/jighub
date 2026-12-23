package deployments_test

import (
	"testing"

	"jighub/internal/authz"
	"jighub/internal/deployments"
)

// Poner algo anterior a lo que hay lo decide una persona, sobre lo que hay puesto en ese momento.
func TestDespliegueAnteriorALoPuesto(t *testing.T) {
	e := setup(t)
	dev := e.user(t, "dani", "contributor")
	bot := e.agent(t, "claude-dani", dev)
	ajena := e.user(t, "fran", "")
	e.environment(t, deployments.EnvironmentInput{Name: "produccion"})
	move := func(w deployments.Who, d deployments.Deployment, to string) error {
		_, err := e.svc.SetState(e.ctx, e.p, w, d.ID, to, "", "")
		return err
	}
	put := func(tx uint64) {
		if err := move(who(e.owner), e.request(t, who(e.owner), "produccion", tx), deployments.StateOK); err != nil {
			t.Fatal(err)
		}
	}

	// Pedido hacia delante, pero se puso algo más nuevo antes de ejecutarlo: el agente ya no lo empieza.
	early := e.request(t, who(bot), "produccion", 3)
	if early.State != deployments.StateAuthorized {
		t.Fatalf("hacia delante: %s", early.State)
	}
	put(4)
	wantKind(t, "se adelantó otro", move(who(bot), early, deployments.StateRunning), deployments.KindConflict, "")
	wantKind(t, "contarlo como hecho", move(who(bot), early, deployments.StateOK), deployments.KindConflict, "")
	wantKind(t, "con token de persona", move(withToken(dev, dev, authz.ProjectRead, authz.ProjectDeploy), early, deployments.StateRunning), deployments.KindConflict, "")

	d := e.request(t, who(bot), "produccion", 2)
	if d.State != deployments.StateRequested {
		t.Fatalf("anterior a lo puesto: %s", d.State)
	}
	for name, w := range map[string]deployments.Who{"agente": who(bot), "de fuera": who(ajena)} {
		_, err := e.svc.Decide(e.ctx, e.p, w, d.ID, true, "", 4)
		wantKind(t, name, err, deployments.KindForbidden, "")
	}
	// Lo que vio ya no es lo que hay.
	put(5)
	_, err := e.svc.Decide(e.ctx, e.p, who(e.owner), d.ID, true, "", 4)
	wantKind(t, "visto viejo", err, deployments.KindConflict, "")
	if _, err := e.svc.Decide(e.ctx, e.p, who(e.owner), d.ID, true, "", 5); err != nil {
		t.Fatal(err)
	}
	if err := move(who(bot), d, deployments.StateRunning); err != nil {
		t.Fatalf("con visto bueno sobre lo puesto: %v", err)
	}
}

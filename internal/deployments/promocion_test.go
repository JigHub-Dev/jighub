package deployments_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/deployments"
)

func TestSoloLoQueYaEstaEnElAnterior(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", Position: 1, RequiresPrevious: true}) // el primero no exige nada
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", Position: 2, RequiresPrevious: true})
	ask := func(env string, tx uint64) error {
		_, err := e.svc.Request(e.ctx, e.p, who(e.owner), deployments.Request{Environment: env, Tx: tx})
		return err
	}
	wantKind(t, "sin nada en pruebas", ask("produccion", 2), deployments.KindInvalid, "invalid")
	d := e.request(t, who(e.owner), "pruebas", 3)
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateOK, "", ""); err != nil {
		t.Fatal(err)
	}
	wantKind(t, "posterior a lo de pruebas", ask("produccion", 4), deployments.KindInvalid, "invalid")
	if err := ask("produccion", 3); err != nil {
		t.Errorf("lo que está en pruebas: %v", err)
	}
}

func TestSoloVersionesPublicadas(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", ReleasedOnly: true})
	_, err := e.svc.Request(e.ctx, e.p, who(e.owner), deployments.Request{Environment: "produccion", Tx: 2})
	wantKind(t, "sin versión", err, deployments.KindInvalid, "invalid")
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO releases (project_id, tag, tx, title, state, created_by, published_at) VALUES ($1, 'v1', 2, 'v1', 'published', 'olga', now())`, e.p.ID); err != nil {
		t.Fatal(err)
	}
	e.request(t, who(e.owner), "produccion", 2)

	// Retirada, un agente ya no la pide; una persona sí.
	if _, err := e.pool.Exec(e.ctx, `UPDATE releases SET withdrawn_at = now() WHERE project_id = $1`, e.p.ID); err != nil {
		t.Fatal(err)
	}
	bot := who(e.owner)
	bot.Actor.Kind = "agent"
	got, err := e.svc.Check(e.ctx, e.p, bot, "produccion", 2)
	if err != nil || !slices.ContainsFunc(got.Refused, func(m string) bool { return strings.Contains(m, "retirada") }) {
		t.Fatalf("agente con una retirada: %+v %v", got, err)
	}
	if got, err = e.svc.Check(e.ctx, e.p, who(e.owner), "produccion", 2); err != nil || len(got.Refused) != 0 {
		t.Fatalf("persona con una retirada: %+v %v", got, err)
	}
}

// Con tiempo mínimo en el anterior, el pedido se admite y espera; pasado el tiempo, empieza.
func TestTiempoEnElAnterior(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", Position: 1})
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", Position: 2, PreviousMinutes: 60})
	env, err := e.svc.Environment(e.ctx, e.p, "produccion")
	if err != nil || !env.RequiresPrevious || env.PreviousMinutes != 60 {
		t.Fatalf("queda con la regla del anterior: %+v %v", env, err)
	}
	d := e.request(t, who(e.owner), "pruebas", 3)
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateOK, "", ""); err != nil {
		t.Fatal(err)
	}
	up := e.request(t, who(e.owner), "produccion", 3)
	if !up.Waiting {
		t.Fatalf("recién puesto en pruebas, espera: %+v", up)
	}
	_, err = e.svc.SetState(e.ctx, e.p, who(e.owner), up.ID, deployments.StateRunning, "", "")
	wantKind(t, "antes de tiempo", err, deployments.KindConflict, "waiting")
	if _, err := e.pool.Exec(e.ctx, "UPDATE deployments SET finished_at = now() - interval '2 hours' WHERE id = $1", d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), up.ID, deployments.StateRunning, "", ""); err != nil {
		t.Errorf("pasado el tiempo: %v", err)
	}
}

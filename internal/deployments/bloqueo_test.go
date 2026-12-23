package deployments_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/deployments"
)

func TestBloquearUnEntorno(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "produccion"})
	for _, tx := range []uint64{2, 3} {
		d := e.request(t, who(e.owner), "produccion", tx)
		if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateOK, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	dev := e.user(t, "dani", "contributor")
	bot := e.agent(t, "bot", dev)
	e.role(t, bot, "contributor")
	agent := withToken(bot, dev, authz.ProjectRead, authz.ProjectDeploy)

	_, err := e.svc.Lock(e.ctx, e.p, agent, "produccion", "")
	wantKind(t, "sin motivo", err, deployments.KindInvalid, "invalid")
	env, err := e.svc.Lock(e.ctx, e.p, who(dev), "produccion", "estoy mirando un fallo")
	if err != nil || !env.Locked() || env.LockedBy != "dani" {
		t.Fatalf("bloquear: %v %+v", err, env)
	}
	_, err = e.svc.Lock(e.ctx, e.p, agent, "produccion", "otra cosa")
	wantKind(t, "ya bloqueado", err, deployments.KindConflict, "conflict")
	_, err = e.svc.Unlock(e.ctx, e.p, agent, "produccion")
	wantKind(t, "un agente no quita lo de otro", err, deployments.KindForbidden, "forbidden")

	d := e.request(t, who(e.owner), "produccion", 4)
	_, err = e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateRunning, "", "")
	wantKind(t, "bloqueado", err, deployments.KindConflict, "waiting")
	if !strings.Contains(err.Error(), "estoy mirando un fallo") {
		t.Errorf("sin el motivo: %v", err)
	}
	if back, err := e.svc.Rollback(e.ctx, e.p, who(e.owner), "produccion"); err != nil {
		t.Errorf("la vuelta atrás: %v", err)
	} else if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), back.ID, deployments.StateRunning, "", ""); err != nil {
		t.Errorf("la vuelta atrás no la frena el bloqueo: %v", err)
	}
	if _, err := e.svc.Unlock(e.ctx, e.p, who(e.owner), "produccion"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateRunning, "", ""); err != nil {
		t.Errorf("tras desbloquear: %v", err)
	}
}

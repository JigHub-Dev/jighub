package deployments_test

import (
	"strings"
	"testing"

	"jighub/internal/deployments"
)

func TestPreguntarAntesDePedir(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", Position: 1})
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", Position: 2, NeedsApproval: true, ApprovalsRequired: 2, RequiresPrevious: true, WaitMinutes: 10})
	c, err := e.svc.Check(e.ctx, e.p, who(e.owner), "produccion", 3)
	if err != nil || len(c.Refused) != 1 || !strings.Contains(c.Refused[0], "pruebas") || c.Approvals != 2 || !strings.Contains(c.Waiting, "espera programada") || c.ReadyAt.IsZero() {
		t.Fatalf("con condiciones: %v %+v", err, c)
	}
	c, err = e.svc.Check(e.ctx, e.p, who(e.owner), "pruebas", 3)
	if err != nil || len(c.Refused) != 0 || c.Approvals != 0 || c.Waiting != "" || c.Retires {
		t.Fatalf("sin condiciones: %v %+v", err, c)
	}
	list, _, err := e.svc.History(e.ctx, e.p, nil, nil, 10)
	if err != nil || len(list) != 0 {
		t.Errorf("preguntar no apunta nada: %v %+v", err, list)
	}
	_, err = e.svc.Check(e.ctx, e.p, who(e.owner), "pruebas", 99)
	wantKind(t, "un @N que no está", err, deployments.KindInvalid, "invalid")
}

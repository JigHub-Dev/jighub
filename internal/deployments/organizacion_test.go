package deployments_test

import (
	"testing"

	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/store"
)

func TestLosEntornosDeVariosProyectos(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", Position: 1})
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", Position: 2, NeedsApproval: true})
	d := e.request(t, who(e.owner), "pruebas", 3)
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateOK, "", ""); err != nil {
		t.Fatal(err)
	}
	e.request(t, who(e.owner), "produccion", 3)

	list, more, err := e.svc.Across(e.ctx, authz.ActorOf(e.owner), []store.Project{e.p})
	if err != nil || more || len(list) != 2 {
		t.Fatalf("lista: %v %v %+v", err, more, list)
	}
	if list[0].Name != "pruebas" || list[0].Tx != 3 || list[0].By != e.owner.Handle || list[1].Name != "produccion" || list[1].Tx != 0 || list[1].Waiting != 1 {
		t.Errorf("contenido: %+v", list)
	}
	out := e.user(t, "de-fuera", "")
	if list, _, err := e.svc.Across(e.ctx, authz.ActorOf(out), []store.Project{e.p}); err != nil || len(list) != 0 {
		t.Errorf("quien no es del proyecto no ve nada: %v %+v", err, list)
	}
}

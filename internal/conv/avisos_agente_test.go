package conv_test

import (
	"context"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Lo dirigido a un agente por su nombre de jig (asignarle, pedirle revisión, un reparo en su cambio) llega a su cuenta, que es
// donde él mira; lo que hace él mismo, no.
func TestElAvisoPorNombreLlegaALaCuentaDelAgente(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	robot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "Robot", ResponsibleUserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	self := conv.Actor{Kind: "agent", UserID: &robot.ID, Name: "robot"}
	for _, from := range []conv.Actor{ana, self} {
		if err := e.svc.Notify(ctx, sub, nil, "robot", "assigned", from, "Un trabajo"); err != nil {
			t.Fatal(err)
		}
	}
	// Una subagente de su sesión es la misma cuenta.
	if err := e.svc.Notify(ctx, sub, nil, "robot/pruebas", "unblocked", ana, "Ya se puede"); err != nil {
		t.Fatal(err)
	}
	got, err := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &robot.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, n := range got {
		kinds[n.Kind] = n.FromName
	}
	if len(got) != 2 || kinds["assigned"] != "ana" || kinds["unblocked"] != "ana" {
		t.Fatalf("avisos del agente = %+v", got)
	}
}

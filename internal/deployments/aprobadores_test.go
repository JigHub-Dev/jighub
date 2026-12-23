package deployments_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

func TestQuienApruebaEnElEntorno(t *testing.T) {
	e := setup(t)
	dev := e.user(t, "dani", "contributor")
	ana, ben := e.user(t, "ana", "maintainer"), e.user(t, "ben", "maintainer")
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", NeedsApproval: true, Approvers: []string{"@Ana"}})
	env, err := e.svc.Environment(e.ctx, e.p, "produccion")
	if err != nil || !slices.Equal(env.Approvers, []string{"ana"}) {
		t.Fatalf("elegidas: %v %+v", err, env.Approvers)
	}
	d := e.request(t, who(dev), "produccion", 3)
	// La cola «Me toca revisar» solo lo enseña a quien puede decidirlo.
	for _, c := range []struct {
		who  store.User
		rows int
	}{{ana, 1}, {ben, 0}, {dev, 0}} {
		rows, err := e.q.ListDeploymentsAwaitingMe(e.ctx, store.ListDeploymentsAwaitingMeParams{ProjectIds: []uuid.UUID{e.p.ID}, Me: c.who.ID, MaxRows: 10})
		if err != nil || len(rows) != c.rows {
			t.Errorf("cola de %s: %v %d filas", c.who.Handle, err, len(rows))
		}
	}
	wantKind(t, "quien no está elegido", e.svc.MayApprove(e.ctx, e.p, who(ben), d), deployments.KindForbidden, "not_an_approver")
	if _, err := e.svc.Decide(e.ctx, e.p, who(ana), d.ID, true, "", 0); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"dani", "nadie", "equipo/no-existe", "otra/ops"} {
		_, _, err := e.svc.SaveEnvironment(e.ctx, e.p, who(e.owner), deployments.EnvironmentInput{Name: "malo", Approvers: []string{bad}})
		wantKind(t, "elegir a "+bad, err, deployments.KindInvalid, "invalid")
	}
}

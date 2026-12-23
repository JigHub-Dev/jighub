package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAltasQueQuedanNoGastan(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	l := &accounts.DailyLimit{Pool: e.pool, PerDay: 2}
	for _, quiero := range []int{2, 2} {
		if n, con, err := l.Left(ctx, e.outsider.ID); err != nil || !con || n != quiero {
			t.Fatalf("quedan %d %v %v", n, con, err)
		}
	}
	if err := l.Spend(ctx, e.outsider.ID, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if n, _, err := l.Left(ctx, e.outsider.ID); err != nil || n != 1 {
		t.Fatalf("tras un alta: %d %v", n, err)
	}
	if _, con, err := (&accounts.DailyLimit{}).Left(ctx, e.outsider.ID); err != nil || con {
		t.Fatalf("sin tope: %v %v", con, err)
	}
}

// La administración está exenta del cupo, pero no con un token que no lleve instance.manage.
func TestCupoConTokenSinElCargo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: e.outsider.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	u := e.outsider
	u.IsInstanceAdmin = true
	l := &accounts.DailyLimit{Pool: e.pool, PerDay: 2}
	if _, con, err := l.Left(ctx, u.ID); err != nil || con {
		t.Fatalf("desde la web no hay cupo: %v %v", con, err)
	}
	actor := authz.ActorOf(u).WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true}})
	if _, con, err := l.Left(authz.WithActor(ctx, func() authz.Actor { return actor }), u.ID); err != nil || !con {
		t.Fatalf("con un token sin la casilla hay cupo: %v %v", con, err)
	}
}

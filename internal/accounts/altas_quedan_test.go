package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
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

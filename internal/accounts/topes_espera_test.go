package accounts_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/tope"
)

func TestElTopeDeCambiosDeCorreoDiceCuandoVuelveYNoAlcanzaAOtraCuenta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for i := range 3 {
		if _, err := e.svc.ChangeNoticeEmail(ctx, e.caller(e.reader), fmt.Sprintf("nueva%d@acme.test", i), true); err != nil {
			t.Fatal(err)
		}
	}
	_, err := e.svc.ChangeNoticeEmail(ctx, e.caller(e.reader), "nueva3@acme.test", true)
	wantKind(t, err, accounts.KindRate, "cuarto cambio del día")
	if d := tope.RetryIn(err); d <= 0 || d > 24*time.Hour {
		t.Errorf("falta la espera: %v", d)
	}
	if _, err := e.svc.ChangeNoticeEmail(ctx, e.caller(e.outsider), "otra@acme.test", true); err != nil {
		t.Errorf("el cupo de una cuenta no es el de otra: %v", err)
	}
}

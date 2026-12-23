package accounts_test

import (
	"context"
	"fmt"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/politica"
	"jighub/internal/store"
)

// El interruptor «clonar sin cuenta»: apagado, un proyecto público no se abre en jig; lo mueve solo quien administra, apagar
// cierra al momento y con modo privado no se enciende.
func TestInterruptorDeLecturasSinCuenta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &fakeSink{}
	e.svc.Sink = sink
	set := func(key, value string) {
		t.Helper()
		if err := e.q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	last := func(want string) {
		t.Helper()
		if len(sink.calls) == 0 || sink.calls[len(sink.calls)-1] != want {
			t.Fatalf("a jig: %v, quería al final %q", sink.calls, want)
		}
	}
	set(politica.SettingPublicReads, "false")
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	last("mante:web:false")
	if _, err := e.svc.SetPublicReads(ctx, e.caller(e.owner), true); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("quien no administra: %v", err)
	}
	for _, on := range []bool{true, false} {
		if pending, err := e.svc.SetPublicReads(ctx, e.caller(e.admin), on); err != nil || pending != 0 {
			t.Fatal(pending, err)
		}
		if on {
			last("admin:web:true")
		} else {
			last("admin:web:false")
		}
		if got, err := politica.PublicReads(ctx, e.q); err != nil || got != on {
			t.Fatalf("el ajuste: %v %v, quería %v", got, err, on)
		}
	}
	// Por orden del servidor no hay cuenta que comprobar y en jig escribe la identidad de servicio (actor «»).
	for _, on := range []bool{true, false} {
		if pending, err := e.svc.SetPublicReadsFromServer(ctx, on); err != nil || pending != 0 {
			t.Fatal(pending, err)
		}
		last(fmt.Sprintf(":web:%v", on))
	}
	set(politica.SettingPrivateMode, "true")
	if _, err := e.svc.SetPublicReads(ctx, e.caller(e.admin), true); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("con modo privado: %v", err)
	}
}

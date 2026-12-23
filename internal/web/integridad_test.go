package web_test

import (
	"context"
	"testing"

	"jighub/internal/integridad"
	"jighub/internal/store"
)

func TestIntegridadSoloParaQuienAdministraEnLaWeb(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	e.srv.SetIntegrity(func(context.Context) integridad.Informe { return integridad.Informe{OK: true, Complete: true} })
	if res := e.get(t, "/admin/integridad"); res.Code != 404 {
		t.Fatalf("sin administrar: %d", res.Code)
	}
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/admin/integridad"), 200, "Todo lo que dice la base está.")
}

package web_test

import (
	"context"
	"testing"

	"jighub/internal/cuentas"
	"jighub/internal/store"
)

func TestAccesosEnCSVSoloParaQuienAdministra(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	var visto cuentas.Filtro
	e.srv.SetInstanceAccounts(func(_ context.Context, f cuentas.Filtro) ([]cuentas.Cuenta, error) {
		visto = f
		return []cuentas.Cuenta{{Usuario: "ana", Tipo: "person", Administra: true, Sesiones: 1}}, nil
	})
	if res := e.get(t, "/admin/cuentas.csv"); res.Code != 404 {
		t.Fatalf("sin administrar: %d", res.Code)
	}
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/admin/cuentas.csv?sin-actividad=90&sin-segundo-paso=1"), 200, "ana,person,sí,no,no,0,0,1,0,")
	if visto != (cuentas.Filtro{SinSegundoPaso: true, SinActividad: 90}) {
		t.Errorf("filtro: %+v", visto)
	}
}

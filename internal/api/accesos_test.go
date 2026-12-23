package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/apiusage"
	"jighub/internal/authz"
	"jighub/internal/cuentas"
	"jighub/internal/store"
)

func TestAccesosDeLaInstalacionSoloParaQuienAdministra(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/instance/accounts"
	var visto cuentas.Filtro
	f.a.SetInstanceAccounts(func(_ context.Context, got cuentas.Filtro) ([]cuentas.Cuenta, error) {
		visto = got
		return []cuentas.Cuenta{{Usuario: "ana", Tipo: "person"}}, nil
	})
	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("sin administrar: %d", code)
	}
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	code, obj, _, _ := f.get(path+"?without_2fa=true&inactive_days=30", f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage))
	if code != http.StatusOK || obj["total"] != float64(1) || obj["truncated"] != false {
		t.Fatalf("la administradora: %d %v", code, obj)
	}
	if visto != (cuentas.Filtro{SinSegundoPaso: true, SinActividad: 30}) {
		t.Errorf("filtro: %+v", visto)
	}
	if code, _, _, _ := f.get(path+"?inactive_days=x", f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusBadRequest {
		t.Errorf("días mal: %d", code)
	}
}

func TestAccesosTraenLaVersionDeCadaCliente(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	rec := apiusage.NewRecorder(f.q)
	f.a.SetUsage(rec)
	f.a.SetInstanceAccounts(func(context.Context, cuentas.Filtro) ([]cuentas.Cuenta, error) {
		return []cuentas.Cuenta{{Usuario: "ana", Tipo: "person"}, {Usuario: "beto", Tipo: "person"}}, nil
	})
	if err := f.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	tok := f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)
	for _, agent := range []string{"jighub-terminal/302", "jighub-terminal/303"} {
		req := httptest.NewRequest("GET", "/api/v1/user", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("User-Agent", agent)
		f.h.ServeHTTP(httptest.NewRecorder(), req)
		if err := rec.Flush(ctx); err != nil {
			t.Fatal(err)
		}
	}
	code, obj, _, _ := f.get("/api/v1/instance/accounts", tok)
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, obj)
	}
	list := obj["accounts"].([]any)
	clients, _ := list[0].(map[string]any)["clients"].([]any)
	if len(clients) != 1 {
		t.Fatalf("lo de ana: %v", list[0])
	}
	if c := clients[0].(map[string]any); c["client"] != "jh" || c["version"] != "303" || c["seen_at"] == nil {
		t.Errorf("la última vista: %v", c)
	}
	if _, has := list[1].(map[string]any)["clients"]; has {
		t.Errorf("beto no ha entrado con ningún programa: %v", list[1])
	}
}

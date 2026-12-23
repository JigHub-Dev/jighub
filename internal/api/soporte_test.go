package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestInformeDeSoporteSoloParaQuienAdministraPorLaAPI(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/instance/support"
	f.a.SetSupportReport(func(context.Context) string { return "informe de prueba" })

	if code, _, _, _ := f.get(path, ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("sin administrar: %d", code)
	}
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	code, obj, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage))
	if code != http.StatusOK || obj["report"] != "informe de prueba" || obj["filename"] == "" {
		t.Fatalf("la administradora: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("agente: %d", code)
	}
}

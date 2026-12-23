package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestOrganizacionesDeLaInstalacionSoloParaQuienAdministra(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/instance/organizations"
	if code, _, _, _ := f.get(path, ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	code, obj, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage))
	if code != http.StatusForbidden || obj["organizations"] != nil {
		t.Fatalf("sin administrar: %d %v", code, obj)
	}
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	code, obj, _, _ = f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage))
	if code != http.StatusOK || obj["total"] == float64(0) {
		t.Fatalf("la administradora: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("agente: %d", code)
	}
}

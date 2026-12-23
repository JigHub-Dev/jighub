package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un token de quien administra hecho antes de instance.manage (user.read y user.notifications bastaban) ya no administra
// nada: ni lee ni cambia. Con el permiso marcado sí, y el de un agente suyo no.
func TestUnTokenDeAntesNoAdministraLaInstalacion(t *testing.T) {
	f := setup(t)
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	old := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications, authz.OrgAudit)
	for _, r := range [][3]string{
		{"GET", "/api/v1/instance/accounts", ""},
		{"GET", "/api/v1/instance/support", ""},
		{"GET", "/api/v1/instance/health", ""},
		{"GET", "/api/v1/instance/registration", ""},
		{"PUT", "/api/v1/instance/registration", `{"closed_by_admin":"closed"}`},
		{"PUT", "/api/v1/instance/announcement", `{"text":"x"}`},
		{"PUT", "/api/v1/instance/maintenance", `{"message":"x"}`},
		{"POST", "/api/v1/instance/accounts/beto/disable", ""},
	} {
		if code, o, _ := f.send(r[0], r[1], old, r[2]); code != http.StatusForbidden {
			t.Errorf("token de antes, %s %s: %d %v", r[0], r[1], code, o)
		}
	}
	// Con el permiso pasa la puerta (el montaje de la prueba no tiene con qué contestar la lista).
	if code, o, _, _ := f.get("/api/v1/instance/accounts", f.token(t, f.ana, f.ana, authz.InstanceManage)); code == http.StatusForbidden || code == http.StatusNotFound || code == http.StatusUnauthorized {
		t.Errorf("con el permiso: %d %v", code, o)
	}
	if code, o, _, _ := f.get("/api/v1/instance/accounts", f.token(t, f.bot, f.ana, authz.InstanceManage)); code != http.StatusForbidden {
		t.Errorf("el de un agente: %d %v", code, o)
	}
}

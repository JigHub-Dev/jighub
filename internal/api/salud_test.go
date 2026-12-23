package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/salud"
	"jighub/internal/store"
)

type saludFija []salud.Senal

func (s saludFija) Mirar(context.Context) []salud.Senal { return s }
func (s saludFija) Canales() []string                   { return nil }

func TestSaludDeLaInstalacionSoloParaQuienLaAdministra(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/instance/health"
	f.a.SetHealth(saludFija{{Clave: salud.Disco, Nombre: "Disco", Estado: salud.Mal, Detalle: "Ocupado al 90 %."}})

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
	checks, _ := obj["checks"].([]any)
	if code != http.StatusOK || obj["ok"] != false || len(checks) != 1 || checks[0].(map[string]any)["state"] != "mal" {
		t.Fatalf("la administradora: %d %v", code, obj)
	}
	// El agente de la administradora no la administra.
	if code, _, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("agente: %d", code)
	}
}

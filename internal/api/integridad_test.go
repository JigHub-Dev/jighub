package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/integridad"
	"jighub/internal/store"
)

func TestIntegridadSoloParaQuienAdministra(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/instance/integrity"
	f.a.SetIntegrity(func(context.Context) integridad.Informe {
		return integridad.Informe{Complete: true, Groups: []integridad.Grupo{{Key: integridad.Proyectos, Total: 1, Bad: 1,
			Problems: []integridad.Problema{{Problem: integridad.Falta, Donde: "no-debe-salir"}}}}}
	})
	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("sin administrar: %d", code)
	}
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	code, obj, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage))
	groups, _ := obj["groups"].([]any)
	if code != http.StatusOK || obj["ok"] != false || len(groups) != 1 {
		t.Fatalf("la administradora: %d %v", code, obj)
	}
	problem := groups[0].(map[string]any)["problems"].([]any)[0].(map[string]any)
	if problem["problem"] != "missing" || len(problem) != 2 {
		t.Errorf("problema: %v", problem)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("agente: %d", code)
	}
}

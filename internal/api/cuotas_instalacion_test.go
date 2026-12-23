package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// linea busca un recurso en la respuesta de …/quotas.
func lineaDeCuota(t *testing.T, obj map[string]any, resource string) map[string]any {
	t.Helper()
	list, _ := obj["resources"].([]any)
	for _, v := range list {
		if m, isMap := v.(map[string]any); isMap && m["resource"] == resource {
			return m
		}
	}
	t.Fatalf("falta %s en %v", resource, obj)
	return nil
}

func TestCuotasDeUnaOrganizacionSoloParaQuienAdministra(t *testing.T) {
	f := setup(t)
	f.a.SetQuota(quota.New(f.pool, true))
	const path = "/api/v1/instance/organizations/acme/quotas"
	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("sin administrar: %d", code)
	}
	if code, _, _ := f.send(http.MethodPut, path+"/projects", f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications, authz.InstanceManage), `{"limit":9}`); code != http.StatusForbidden {
		t.Fatalf("fijar sin administrar: %d", code)
	}
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	write := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications, authz.InstanceManage)
	if code, _, _ := f.send(http.MethodPut, path+"/projects", f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications), `{"limit":9}`); code != http.StatusForbidden {
		t.Fatalf("fijar sin user.notifications: %d", code)
	}
	code, obj, _ := f.send(http.MethodPut, path+"/projects", write, `{"limit":9,"note":"ampliación"}`)
	if code != http.StatusOK {
		t.Fatalf("fijar: %d %v", code, obj)
	}
	line := lineaDeCuota(t, obj, "projects")
	if line["limit"] != float64(9) || line["used"] != float64(2) || line["override"] == nil {
		t.Fatalf("excepción: %v", line)
	}
	for _, bad := range []string{`{}`, `{"limit":1,"unlimited":true}`, `{"limit":-1}`} {
		if code, _, _ := f.send(http.MethodPut, path+"/projects", write, bad); code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _, _ := f.send(http.MethodPut, path+"/nada", write, `{"limit":1}`); code != http.StatusUnprocessableEntity {
		t.Errorf("recurso que no existe: %d", code)
	}
	if code, obj, _ = f.send(http.MethodDelete, path+"/projects", write, ""); code != http.StatusOK || lineaDeCuota(t, obj, "projects")["override"] != nil {
		t.Fatalf("quitar: %d %v", code, obj)
	}
	if code, _, _ = f.send(http.MethodDelete, path+"/projects", write, ""); code != http.StatusNotFound {
		t.Fatalf("quitar lo que no está: %d", code)
	}
	if code, obj, _ = f.send(http.MethodPut, "/api/v1/instance/organizations/acme/plan", write, `{"plan":"equipo"}`); code != http.StatusOK || obj["plan"] != "equipo" {
		t.Fatalf("plan: %d %v", code, obj)
	}
	if code, _, _ = f.send(http.MethodPut, "/api/v1/instance/organizations/acme/plan", write, `{"plan":"nada"}`); code != http.StatusNotFound {
		t.Fatalf("plan que no existe: %d", code)
	}

	f.a.SetQuota(quota.New(f.pool, false))
	if code, _, _ = f.send(http.MethodPut, path+"/projects", write, `{"limit":1}`); code != http.StatusConflict {
		t.Fatalf("instalación de una empresa: %d", code)
	}
}

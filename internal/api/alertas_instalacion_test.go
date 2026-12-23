package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/salud"
	"jighub/internal/store"
)

func TestAvisosDeLaInstalacion(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/instance/alerts"
	f.a.SetHealth(&salud.Vigia{Pool: f.pool})

	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("sin administrar: %d", code)
	}
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	writes := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications, authz.InstanceManage)

	body := `{"email":false,"mute_hours":4,"recipients":["` + f.ana.Handle + `"]}`
	old := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications)
	if code, _, _ := f.send("PUT", path+"/disco", old, body); code != http.StatusForbidden {
		t.Fatalf("sin instance.manage: %d", code)
	}
	code, obj, _ := f.send("PUT", path+"/disco", writes, body)
	if code != http.StatusOK {
		t.Fatalf("cambiar: %d %v", code, obj)
	}
	disk := alertOf(t, obj, "disco")
	if to, _ := disk["recipients"].([]any); disk["email"] != false || disk["webhook"] != true || disk["muted_until"] == nil || len(to) != 1 {
		t.Fatalf("lo guardado: %v", disk)
	}
	if other := alertOf(t, obj, "jigd"); other["email"] != true || other["muted_until"] != nil {
		t.Fatalf("las demás no cambian: %v", other)
	}
	if code, _, _ := f.send("PUT", path+"/no-hay", writes, body); code != http.StatusNotFound {
		t.Fatalf("clave desconocida: %d", code)
	}
	for _, bad := range []string{`{}`, `{"recipients":["nadie"]}`, `{"mute_hours":9999}`} {
		if code, _, _ := f.send("PUT", path+"/disco", writes, bad); code != http.StatusUnprocessableEntity {
			t.Fatalf("%v: %d", bad, code)
		}
	}
	code, obj, _ = f.send("DELETE", path+"/disco", writes, "")
	if disk = alertOf(t, obj, "disco"); code != http.StatusOK || disk["email"] != true || disk["muted_until"] != nil {
		t.Fatalf("de fábrica: %d %v", code, disk)
	}
}

func alertOf(t *testing.T, obj map[string]any, key string) map[string]any {
	t.Helper()
	list, _ := obj["alerts"].([]any)
	for _, x := range list {
		if m, _ := x.(map[string]any); m["key"] == key {
			return m
		}
	}
	t.Fatalf("no está %q en %v", key, obj)
	return nil
}

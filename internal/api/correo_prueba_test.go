package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/comprobar"
	"jighub/internal/store"
)

func TestCorreoDePruebaPideAdministrarYPermisoDeEscribir(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/instance/mail-test"
	sent := 0
	f.a.SetMailTest(func(context.Context, string) []comprobar.Resultado {
		sent++
		return []comprobar.Resultado{{Estado: comprobar.Mal, Nombre: "Correo", Detalle: "no contesta"}}
	})
	both := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications, authz.InstanceManage)
	if code := f.postMailTest(path, both); code != http.StatusForbidden || sent != 0 {
		t.Fatalf("sin administrar: %d, envíos %d", code, sent)
	}
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	if code := f.postMailTest(path, f.token(t, f.ana, f.ana, authz.UserRead)); code != http.StatusForbidden || sent != 0 {
		t.Fatalf("solo lectura: %d, envíos %d", code, sent)
	}
	code := f.postMailTest(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications, authz.InstanceManage))
	// Sin correo en la cuenta no se manda nada.
	if f.ana.Email == nil && (code != http.StatusConflict || sent != 0) {
		t.Fatalf("sin correo: %d, envíos %d", code, sent)
	}
	if f.ana.Email != nil && (code != http.StatusOK || sent != 1) {
		t.Fatalf("con correo: %d, envíos %d", code, sent)
	}
}

func (f *fixture) postMailTest(path, token string) int {
	req := httptest.NewRequest("POST", path, nil)
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w.Code
}

package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/informeuso"
	"jighub/internal/store"
)

func TestLaMedicionSoloLaVeQuienAdministraPorLaAPI(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/instance/metering"
	var asked time.Time
	f.a.SetInstanceMetering(func(_ context.Context, month time.Time) (informeuso.Medicion, error) {
		asked = month
		return informeuso.Medicion{Month: month.Format("2006-01"), Organizations: []informeuso.Uso{{Slug: "acme", Runs: 4}}}, nil
	})
	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("sin administrar: %d", code)
	}
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	code, obj, _, _ := f.get(path+"?month=2026-01", f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage))
	if code != http.StatusOK || obj["month"] != "2026-01" || asked.Month() != time.January {
		t.Fatalf("la administradora: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(path+"?month=enero", f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusBadRequest {
		t.Fatalf("mes mal escrito: %d", code)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("agente: %d", code)
	}
}

package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestInformeDeSoporteSoloParaQuienAdministra(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	e.srv.SetSupportReport(func(context.Context) string { return "informe de prueba\n" })
	if res := e.get(t, "/admin/diagnostico"); res.Code != 404 {
		t.Fatalf("sin administrar: %d", res.Code)
	}
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/admin"), 200, "Informe de soporte", "/admin/diagnostico?descargar=1")
	res := e.get(t, "/admin/diagnostico")
	expect(t, res, 200, "informe de prueba")
	if d := res.Header().Get("Content-Disposition"); d != "" {
		t.Errorf("al leerlo no se descarga: %q", d)
	}
	res = e.get(t, "/admin/diagnostico?descargar=1")
	expect(t, res, 200, "informe de prueba")
	if d := res.Header().Get("Content-Disposition"); !strings.Contains(d, "attachment") || !strings.Contains(d, "jighub-soporte-") {
		t.Errorf("descarga: %q", d)
	}
}

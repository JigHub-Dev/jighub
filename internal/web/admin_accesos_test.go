package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/cuentas"
	"jighub/internal/store"
)

func TestAccesosEnLaWebSoloParaQuienAdministra(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	var seen cuentas.Filtro
	visto := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)
	e.srv.SetInstanceAccounts(func(_ context.Context, f cuentas.Filtro) ([]cuentas.Cuenta, error) {
		seen = f
		return []cuentas.Cuenta{{Usuario: "carmen", Tipo: "person", Actividad: &visto}, {Usuario: "bot", Tipo: "agent", Keys: 1}}, nil
	})
	if w := e.get(t, "/admin/accesos"); w.Code != 404 || strings.Contains(body(w), "carmen") {
		t.Fatalf("sin administrar: %d", w.Code)
	}
	_, _ = e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := *e
	other.cookie = e.loginAs(t, "beto")
	if w := other.get(t, "/admin/accesos"); w.Code != 404 || strings.Contains(body(w), "carmen") {
		t.Fatalf("otra cuenta: %d", w.Code)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/admin/accesos?sin-actividad=90&sin-segundo-paso=1"), 200, "@carmen", "sin segundo paso", "última actividad 2026-03-04", "solo tokens")
	if seen != (cuentas.Filtro{SinSegundoPaso: true, SinActividad: 90}) {
		t.Errorf("filtro: %+v", seen)
	}
}

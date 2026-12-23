package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestOrganizacionesSinDuenoEnLaAdministracion(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	_, _ = e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := *e
	other.cookie = e.loginAs(t, "beto")
	for _, p := range []string{"/admin/organizaciones?sin-dueno=1", "/admin/organizaciones/equipo"} {
		if w := other.get(t, p); w.Code != 404 {
			t.Errorf("%s sin administrar: %d", p, w.Code)
		}
	}
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'beto'`); err != nil {
		t.Fatal(err)
	}
	if b := body(other.get(t, "/admin/organizaciones?sin-dueno=1")); strings.Contains(b, "/admin/organizaciones/equipo") {
		t.Error("«equipo» tiene dueña activa y no debe salir")
	}
	// Con la única dueña desactivada, nadie la dirige.
	if _, err := e.pl.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	expect(t, other.get(t, "/admin/organizaciones?sin-dueno=1"), 200, "/admin/organizaciones/equipo", "sin dueños activos")
	expect(t, other.get(t, "/admin/organizaciones/equipo"), 200, "Espacio")
}

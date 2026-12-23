package web_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/store"
)

// Cerrar las altas desde la administración: quien no administra no ve ni cambia nada, y desde la web no se abre.
func TestAltasDesdeLaAdministracion(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Signup = auth.SignupInvite })
	e.login(t)
	ctx := context.Background()
	rules := func() accounts.SignupRules {
		t.Helper()
		r, err := accounts.ReadSignupRules(ctx, e.q)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// Ana es dueña de la organización pero no administra la instalación.
	if w := e.get(t, "/admin/altas"); w.Code != 404 {
		t.Errorf("GET sin administrar: %d", w.Code)
	}
	if w := e.cpost(t, "/admin/altas", url.Values{"registro": {"closed"}}); w.Code != 404 {
		t.Errorf("POST sin administrar: %d", w.Code)
	}
	if !rules().Empty() {
		t.Fatal("una no administradora cerró las altas")
	}
	_, _ = e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := *e
	other.cookie = e.loginAs(t, "beto")
	if w := other.get(t, "/admin/altas"); w.Code != 404 {
		t.Errorf("GET de otra cuenta: %d", w.Code)
	}
	if w := other.cpost(t, "/admin/altas", url.Values{"registro": {"closed"}}); w.Code != 404 || !rules().Empty() {
		t.Errorf("POST de otra cuenta: %d %+v", w.Code, rules())
	}

	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/admin/altas"), 200, "Quién puede crear", "Cerrado", "Como diga la configuración (invite)")

	// Abrir más que la configuración no es una opción: se ignora.
	if w := e.cpost(t, "/admin/altas", url.Values{"registro": {"open"}}); w.Code != 422 || !rules().Empty() {
		t.Errorf("abrir desde la web: %d %+v", w.Code, rules())
	}
	expect(t, e.cpost(t, "/admin/altas", url.Values{"registro": {""}, "bloqueados": {"no es un dominio"}}), 422, "no es un dominio")

	w := e.cpost(t, "/admin/altas", url.Values{"registro": {"closed"}, "dominios": {"empresa.example"}, "bloqueados": {"@Malo.example"}})
	if w.Code != 303 {
		t.Fatalf("cerrar: %d", w.Code)
	}
	got := rules()
	if got.Policy != "closed" || len(got.Domains) != 1 || len(got.Blocked) != 1 || got.Blocked[0] != "malo.example" {
		t.Fatalf("guardado: %+v", got)
	}
	// Lo cerrado rige en la puerta, sin reiniciar.
	anon := *e
	anon.cookie = nil
	expect(t, anon.get(t, "/registro"), 200, "No se admiten cuentas nuevas")
}

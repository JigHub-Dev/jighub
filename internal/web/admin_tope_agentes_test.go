package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/config"
)

// La administración sube el tope de agentes de una persona en dos pasos y queda en la auditoría.
func TestAdminSubirElTopeDeAgentes(t *testing.T) {
	e := newCloudEnv(t, func(c *config.Config) { c.AgentsPerPerson = 50 })
	e.login(t)
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `INSERT INTO users (handle, display_name) VALUES ('beto', 'Beto')`); err != nil {
		t.Fatal(err)
	}
	const page = "/admin/cuentas/beto/agentes"
	if w := e.get(t, page); w.Code != 404 {
		t.Fatalf("sin administrar: %d", w.Code)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	grants := func() (n int) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, "SELECT COALESCE(max(max_agents), 0) FROM agent_grants").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	expect(t, e.get(t, page), 200, "Agentes de @beto", "Es el tope de la instalación")
	expect(t, e.cpost(t, page, url.Values{"tope": {"50"}}), 422, "mayor que el de la instalación")
	expect(t, e.cpost(t, page, url.Values{"tope": {"200"}}), 200, "pasa de un tope de 50 agentes a 200", "Confirmar el cambio")
	if grants() != 0 {
		t.Fatal("sin confirmar no cambia nada")
	}
	expect(t, e.cpost(t, page, url.Values{"tope": {"200"}, "confirmar": {"si"}}), 303)
	if got := grants(); got != 200 {
		t.Fatalf("tope guardado: %d", got)
	}
	if b := body(e.get(t, "/admin/auditoria?accion=agent.limit.set")); !strings.Contains(b, "Cambió el tope de agentes de una persona") {
		t.Error("falta en la auditoría")
	}
	expect(t, e.cpost(t, page, url.Values{"tope": {"0"}, "confirmar": {"si"}}), 303)
	if grants() != 0 {
		t.Error("no volvió al tope de la instalación")
	}
}

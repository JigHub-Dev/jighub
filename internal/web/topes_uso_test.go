package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/config"
)

// Quién topó con la API lo ve solo la administración; el formulario de proyecto nuevo y el aviso de la web dicen cuánto se lleva
// y qué hacer.
func TestUsoFrenteALosTopes(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.AgentsPerDay = 1 })
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if w := e.cpost(t, "/ajustes/agentes", map[string][]string{"handle": {"bot-uno"}}); w.Code >= 400 {
		t.Fatalf("crear el agente: %d %s", w.Code, w.Body.String())
	}
	if page := body(e.get(t, "/ajustes/agentes")); !strings.Contains(page, "Altas de agentes en las últimas 24 horas: 1 de 1.") || !strings.Contains(page, "Vuelve a haber sitio dentro de") {
		t.Errorf("la página de agentes no dice cuánto se lleva:\n%s", page)
	}

	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	const title = "Rechazadas por demasiadas peticiones"
	if page := body(e.get(t, "/admin/cuentas")); strings.Contains(page, title) {
		t.Error("sin rechazos no hay lista")
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO api_usage (day, kind, subject_id, user_id, route, requests, errors, limited, org_id)
		SELECT current_date, 'token', gen_random_uuid(), id, 'GET /api/v1/user', 9, 0, 7, NULL FROM users WHERE handle = 'bot-uno'`); err != nil {
		t.Fatal(err)
	}
	if page := body(e.get(t, "/admin/cuentas")); !strings.Contains(page, title) || !strings.Contains(page, "@bot-uno") || !strings.Contains(page, "7 peticiones rechazadas") {
		t.Errorf("la administración no ve quién topó:\n%s", page)
	}

	// Quien no administra la instalación no ve la lista, aunque dirija la organización.
	other, _ := e.account(t, "otra", org.Slug, "owner")
	if w := other.get(t, "/admin/cuentas"); w.Code == 200 || strings.Contains(w.Body.String(), "7 peticiones rechazadas") {
		t.Errorf("la lista la vio quien no administra: %d", w.Code)
	}
}

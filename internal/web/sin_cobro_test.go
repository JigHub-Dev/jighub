package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/config"
)

// En la nube, sin un proveedor que cobre, un dueño no sube de plan por ninguna vía; la administración sí, confirmando quién es.
func TestNadieSubeDePlanSinPagar(t *testing.T) {
	e := newCloudEnv(t, func(c *config.Config) { c.OpenOrgs = true })
	e.login(t) // ana: dueña de «equipo», sin rol de administración
	admin := e.addUser(t, "raiz", "", true)
	const facturacion = "/orgs/equipo/facturacion"
	intacto := func(via, plan string) {
		t.Helper()
		if n := e.cuenta(t, `SELECT count(*) FROM org_subscriptions s JOIN organizations o ON o.id = s.org_id WHERE o.slug = 'equipo' AND s.plan_key = $1`, plan); n != 1 {
			t.Fatalf("%s: el plan de equipo dejó de ser %s", via, plan)
		}
		if n := e.cuenta(t, `SELECT count(*) FROM invoices`) + e.cuenta(t, `SELECT count(*) FROM org_subscriptions WHERE trial_used`); n != 0 {
			t.Fatalf("%s: quedó una factura o una prueba gastada", via)
		}
	}

	b := expect(t, e.get(t, facturacion), 200, "Gratis", "lo asigna quien administra la instalación")
	for _, no := range []string{"Cambiar a este plan", "Método de pago", "prueba gratis", "USD", "Cancelar la suscripción", "Cambiar el plan (administrador)"} {
		if strings.Contains(b, no) {
			t.Errorf("sin cobros la pantalla no debe decir %q", no)
		}
	}

	// Formularios de dueño enviados a mano, dos veces (la prueba gratis repetida).
	for range 2 {
		for path, form := range map[string]url.Values{
			"/plan": {"plan": {"empresa"}}, "/metodo": {"metodo": {"tarjeta-4242"}}, "/cancelar": {}, "/reanudar": {},
		} {
			w := e.cpost(t, facturacion+path, form)
			expect(t, e.follow(t, w, facturacion), 200, "Los planes los asigna quien administra la instalación")
		}
		w := e.cpost(t, facturacion+"/plan", url.Values{"plan": {"equipo"}})
		expect(t, e.follow(t, w, facturacion), 200, "Los planes los asigna quien administra la instalación")
	}
	intacto("formularios de dueño", "gratis")

	// Límites a mano y vía de la administración.
	w := e.cpost(t, facturacion+"/limites", url.Values{"recurso": {"storage_mb"}, "ilimitado": {"1"}})
	expect(t, e.follow(t, w, facturacion), 200, "Solo el administrador")
	if w := e.cpost(t, "/admin/organizaciones/equipo/plan", url.Values{"plan": {"empresa"}}); w.Code != 404 {
		t.Errorf("la ruta de administración para un dueño: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM org_quota_overrides`); n != 0 {
		t.Fatal("un dueño fijó un límite a mano")
	}
	intacto("administración sin serlo", "gratis")

	// Token de API: no puede pedir permisos de facturación ni de administración y no abre los formularios web.
	for _, perm := range []authz.Action{authz.OrgBilling, authz.OrgBillingRead, authz.InstanceRead} {
		if authz.IsTokenGrantable(perm) {
			t.Errorf("%s no puede ir en un token ni en una aplicación OAuth", perm)
		}
		w := e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"x"}, "dias": {"30"}, "permiso": {string(perm)}, "alcance": {"todos"}})
		if tokenRe.MatchString(body(w)) {
			t.Errorf("se creó un token con %s", perm)
		}
	}
	tok := tokenRe.FindString(body(e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"org.read"}, "alcance": {"todos"}})))
	if tok == "" {
		t.Fatal("no apareció el token")
	}
	bearer := func(method, path, form string) int {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		r.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		return rec.Code
	}
	for _, p := range []string{facturacion + "/plan", "/admin/organizaciones/equipo/plan"} {
		bearer(http.MethodPost, p, "plan=empresa")
	}
	for _, p := range []string{"/api/v1/orgs/equipo", "/api/v1/orgs/equipo/plan", "/api/v1/orgs/equipo/billing", "/scim/v2/equipo/plan"} {
		for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch} {
			if code := bearer(m, p, "plan=empresa"); code < 400 {
				t.Errorf("%s %s respondió %d", m, p, code)
			}
		}
	}
	intacto("token y API", "gratis")

	// Crear una organización pidiendo el plan en el formulario.
	expect(t, e.cpost(t, "/orgs", url.Values{"slug": {"acme"}, "nombre": {"Acme"}, "plan": {"empresa"}, "plan_key": {"empresa"}}), http.StatusSeeOther)
	if n := e.cuenta(t, `SELECT count(*) FROM org_subscriptions s JOIN organizations o ON o.id = s.org_id WHERE o.slug = 'acme' AND s.plan_key = 'gratis'`); n != 1 {
		t.Fatal("la organización nueva debe nacer en Gratis")
	}

	// La administración: sin confirmar no cambia nada; confirmada, sí, y queda auditado.
	ana := e.cookie
	// Con una identidad que comprobar, una sesión de hace rato ya no basta.
	e.sql(t, `INSERT INTO identities (user_id, provider, subject, login, email, email_verified, display_name, avatar_url) VALUES ($1, 'github', '1', 'raiz', 'r@x.test', true, 'Raíz', '')`, admin.ID)
	e.cookie = e.sesionSinConfirmar(t, "raiz")
	expect(t, e.cpost(t, "/admin/organizaciones/equipo/plan", url.Values{"plan": {"empresa"}}), 200, pideConfirmar)
	intacto("administración sin confirmar", "gratis")
	e.sessionFor(t, admin.ID)
	raiz := e.cookie
	expect(t, e.get(t, "/admin/organizaciones/equipo"), 200, "Plan nuevo", "Cambiar plan")
	w = e.cpost(t, "/admin/organizaciones/equipo/plan", url.Values{"plan": {"equipo"}})
	expect(t, e.follow(t, w, "/admin/organizaciones/equipo"), 200, "está ahora en el plan Equipo")
	intacto("administración", "equipo")
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events a JOIN users u ON u.id = a.actor_id WHERE a.action = 'billing.plan.changed' AND u.handle = 'raiz'`); n != 1 {
		t.Errorf("el cambio de la administración debe quedar auditado: %d", n)
	}

	// Bajar de plan por encima del tope: el dueño no puede; la administración sí y no se borra nada.
	e.cookie = ana
	for _, h := range []string{"bot-a", "bot-b", "bot-c", "bot-d"} {
		expect(t, e.cpost(t, "/orgs/equipo/agentes", url.Values{"handle": {h}}), http.StatusSeeOther)
	}
	e.cpost(t, facturacion+"/cancelar", nil)
	intacto("el dueño no baja de plan", "equipo")
	e.cookie = raiz
	expect(t, e.cpost(t, "/admin/organizaciones/equipo/plan", url.Values{"plan": {"gratis"}}), http.StatusSeeOther)
	expect(t, e.get(t, facturacion), 200, "Sobre la cuota", "4 de 3")
	if n := e.cuenta(t, `SELECT count(*) FROM users WHERE handle LIKE 'bot-%'`); n != 4 {
		t.Errorf("bajar de plan no borra nada: quedan %d agentes", n)
	}

	// Un plan de pago conseguido con el proveedor de pruebas se retira al arrancar.
	e.sql(t, `UPDATE org_subscriptions SET plan_key = 'empresa', provider = 'sim', status = 'prueba', current_period_end = now() + interval '14 days'
		WHERE org_id = (SELECT id FROM organizations WHERE slug = 'equipo')`)
	e.srv.Bootstrap(context.Background())
	intacto("arranque", "gratis")
}

// En una instalación de una empresa no hay planes que asignar.
func TestPlanDeLaAdministracionSoloEnCloud(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	b := expect(t, e.get(t, "/admin/organizaciones/equipo"), 200, "Miembros")
	if strings.Contains(b, "Plan nuevo") {
		t.Error("en single no hay planes")
	}
}

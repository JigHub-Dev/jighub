package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/billing"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// cobra es el proveedor de pruebas declarando que cobra: el recorrido de autoservicio que hará uno real.
type cobra struct{ billing.Sim }

func (cobra) Charges() bool { return true }

// newCloudEnv es newEnv con el servidor en modo cloud (cuotas y planes encendidos).
func newCloudEnv(t *testing.T, opts ...func(*config.Config)) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeCloud, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir(),
		OwnerStorageMB: 5120}
	for _, o := range opts {
		o(&cfg)
	}
	srv, err := web.New(context.Background(), cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	return &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
}

// follow repite un GET llevando la cookie del aviso que dejó la respuesta anterior.
func (e *env) follow(t *testing.T, prev *httptest.ResponseRecorder, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	r.AddCookie(e.cookie)
	for _, c := range prev.Result().Cookies() {
		if c.Name == "jighub_aviso" && c.MaxAge >= 0 {
			r.AddCookie(c)
		}
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) addUser(t *testing.T, handle, role string, admin bool) store.User {
	t.Helper()
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	if admin {
		if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: u.ID, IsInstanceAdmin: true}); err != nil {
			t.Fatal(err)
		}
	}
	if role != "" {
		org, _ := e.q.GetOrgBySlug(ctx, "equipo")
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	return u
}

func TestFacturacionEnSingleNoLimitaNada(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	b := expect(t, e.get(t, "/orgs/equipo/facturacion"), 200, "Plan y facturación", "Autoalojado", "nada se limita", "una sola empresa")
	if strings.Contains(b, "Cambiar a este plan") || strings.Contains(b, "Método de pago") {
		t.Error("en single no hay planes que cambiar ni método de pago")
	}
	// La pestaña solo aparece en cloud.
	if b := body(e.get(t, "/orgs/equipo/miembros")); strings.Contains(b, "/orgs/equipo/facturacion") {
		t.Error("la pestaña «Plan y facturación» no debe verse en single")
	}
	w := e.cpost(t, "/orgs/equipo/facturacion/plan", url.Values{"plan": {"equipo"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST de plan en single: %d", w.Code)
	}
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion"), 200, "Esta instalación es de una sola empresa")
	// Crear proyectos y agentes nunca se frena en single.
	for _, h := range []string{"bot-a", "bot-b", "bot-c", "bot-d", "bot-e"} {
		if w := e.cpost(t, "/orgs/equipo/agentes", url.Values{"handle": {h}}); w.Code != http.StatusSeeOther || strings.Contains(w.Header().Get("Location"), "/agentes") && !strings.HasSuffix(w.Header().Get("Location"), h) {
			t.Fatalf("agente %s en single: %d %s", h, w.Code, w.Header().Get("Location"))
		}
	}
}

func TestFacturacionPantallaYCambioDePlan(t *testing.T) {
	e := newCloudEnv(t)
	e.srv.SetBillingProviderForTest(cobra{})
	e.login(t) // ana: dueña de «equipo»
	b := expect(t, e.get(t, "/orgs/equipo/facturacion"), 200,
		"Plan y facturación", "Modo de prueba: no se cobra nada", "Gratis", "Uso", "<progress", "Miembros e invitaciones pendientes",
		"Cambiar a este plan", "Método de pago de prueba", "Todavía no hay facturas", "Espacio (código, historial y adjuntos del dueño)", "Historia de auditoría")
	if !strings.Contains(b, `/orgs/equipo/facturacion"`) {
		t.Error("la pestaña «Plan y facturación» debe verse en cloud")
	}
	if strings.Contains(b, "4242") && strings.Contains(b, "1234") {
		t.Error("nunca se muestra un número de tarjeta")
	}
	// Sin método de pago los botones de cambio están deshabilitados y se explica por qué.
	if !strings.Contains(b, "Elige un método de pago de prueba") || !strings.Contains(b, "disabled") {
		t.Error("sin método de pago no se puede cambiar de plan")
	}

	w := e.cpost(t, "/orgs/equipo/facturacion/plan", url.Values{"plan": {"equipo"}})
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion"), 200, "Elige antes un método de pago de prueba")
	expect(t, e.cpost(t, "/orgs/equipo/facturacion/metodo", url.Values{"metodo": {"tarjeta-4242"}}), http.StatusSeeOther)
	expect(t, e.cpost(t, "/orgs/equipo/facturacion/metodo", url.Values{"metodo": {"visa-real"}}), http.StatusSeeOther)

	w = e.cpost(t, "/orgs/equipo/facturacion/plan", url.Values{"plan": {"equipo"}})
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion"), 200, "Empezó la prueba gratis del plan Equipo", "En prueba", "Visa de prueba terminada en 4242")
	w = e.cpost(t, "/orgs/equipo/facturacion/plan", url.Values{"plan": {"empresa"}})
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion"), 200, "Ahora estás en el plan Empresa", "F-000001", "99,00 USD", "Pagada", "Cancelar la suscripción", "Se renueva el")

	// La factura: pantalla, documento descargable y número ajeno.
	expect(t, e.get(t, "/orgs/equipo/facturacion/facturas/F-000001"), 200, "Factura F-000001", "Plan Empresa", "Modo de prueba: no se cobra nada", "no es una factura fiscal", "Descargar")
	dl := e.get(t, "/orgs/equipo/facturacion/facturas/F-000001/descarga")
	expect(t, dl, 200, "<!doctype html>", "Factura F-000001", "99,00 USD", "sim_in_")
	if cd := dl.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "factura-F-000001.html") {
		t.Errorf("la descarga debe ser un adjunto: %q", cd)
	}
	if w := e.get(t, "/orgs/equipo/facturacion/facturas/F-000099"); w.Code != 404 {
		t.Errorf("factura inexistente: %d", w.Code)
	}

	// Cancelar y reanudar.
	w = e.cpost(t, "/orgs/equipo/facturacion/cancelar", nil)
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion"), 200, "Suscripción cancelada", "Mantener la suscripción", "Cancelada: el plan sigue hasta")
	w = e.cpost(t, "/orgs/equipo/facturacion/reanudar", nil)
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion"), 200, "La suscripción sigue")

	// Un POST sin origen se rechaza.
	r := httptest.NewRequest(http.MethodPost, origin+"/orgs/equipo/facturacion/plan", strings.NewReader("plan=equipo"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("POST sin origen: %d", rec.Code)
	}
}

func TestFacturacionPermisos(t *testing.T) {
	e := newCloudEnv(t)
	e.srv.SetBillingProviderForTest(cobra{})
	e.login(t)
	maint := e.addUser(t, "mante", "maintainer", false)
	reader := e.addUser(t, "lector", "reader", false)
	outsider := e.addUser(t, "fuera", "", false)
	admin := e.addUser(t, "raiz", "", true)

	// Un mantenedor ve el plan pero no puede cambiarlo.
	e.sessionFor(t, maint.ID)
	b := expect(t, e.get(t, "/orgs/equipo/facturacion"), 200, "Plan y facturación", "Gratis", "Uso")
	if strings.Contains(b, "Cambiar a este plan") || strings.Contains(b, "Guardar método") || strings.Contains(b, "Límites a mano") {
		t.Error("un mantenedor solo ve: nada de botones de gestión")
	}
	w := e.cpost(t, "/orgs/equipo/facturacion/plan", url.Values{"plan": {"equipo"}})
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion"), 200, "No tienes permiso")
	w = e.cpost(t, "/orgs/equipo/facturacion/metodo", url.Values{"metodo": {"tarjeta-4242"}})
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion"), 200, "No tienes permiso")
	// Ni los límites a mano.
	if w := e.get(t, "/orgs/equipo/facturacion/limites"); w.Code != 404 {
		t.Errorf("límites a mano para un mantenedor: %d", w.Code)
	}
	// Un lector no ve «Plan y facturación» y un externo ni siquiera la organización.
	e.sessionFor(t, reader.ID)
	if w := e.get(t, "/orgs/equipo/facturacion"); w.Code != 403 {
		t.Errorf("lector: %d", w.Code)
	}
	if b := body(e.get(t, "/orgs/equipo/miembros")); strings.Contains(b, "/orgs/equipo/facturacion") {
		t.Error("un lector no ve la pestaña")
	}
	e.sessionFor(t, outsider.ID)
	if w := e.get(t, "/orgs/equipo/facturacion"); w.Code != 404 {
		t.Errorf("externo: %d", w.Code)
	}
	if w := e.get(t, "/orgs/equipo/facturacion/facturas/F-000001"); w.Code != 404 {
		t.Errorf("factura para un externo: %d", w.Code)
	}
	// Sin sesión, una organización privada no existe.
	setOrgPrivate(t, e, "equipo", true)
	e.cookie = nil
	if w := e.get(t, "/orgs/equipo/facturacion"); w.Code != http.StatusNotFound {
		t.Errorf("sin sesión: %d", w.Code)
	}

	// El administrador de la instalación ve los límites a mano y los fija.
	e.sessionFor(t, admin.ID)
	expect(t, e.get(t, "/orgs/equipo/facturacion"), 200, "Límites a mano (administrador)")
	expect(t, e.get(t, "/orgs/equipo/facturacion/limites"), 200, "Límites a mano", "miembros", "Fijar límite", "Retención de la auditoría")
	w = e.cpost(t, "/orgs/equipo/facturacion/limites", url.Values{"recurso": {"members"}, "valor": {"12"}, "nota": {"acuerdo con ventas"}})
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion/limites"), 200, "Límite fijado a mano", "(fijado a mano)", "acuerdo con ventas", "Volver al plan")
	expect(t, e.get(t, "/orgs/equipo/facturacion"), 200, "3 de 12", "Límite fijado por el administrador")
	w = e.cpost(t, "/orgs/equipo/facturacion/limites", url.Values{"recurso": {"projects"}, "valor": {"abc"}})
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion/limites"), 200, "Escribe un número entero")
	w = e.cpost(t, "/orgs/equipo/facturacion/limites", url.Values{"recurso": {"agents"}, "ilimitado": {"1"}})
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion/limites"), 200, "Límite fijado a mano")
	w = e.cpost(t, "/orgs/equipo/facturacion/limites/quitar", url.Values{"recurso": {"members"}})
	expect(t, e.follow(t, w, "/orgs/equipo/facturacion/limites"), 200, "Volvió a valer el límite del plan")
}

// Al agotar una cuota, la web muestra un aviso con el enlace a «Plan y facturación» y la API del organismo responde 402.
func TestCuotaAgotadaEnLaWeb(t *testing.T) {
	e := newCloudEnv(t)
	e.login(t) // dueña; Gratis permite 3 agentes
	for _, h := range []string{"bot-a", "bot-b", "bot-c"} {
		if w := e.cpost(t, "/orgs/equipo/agentes", url.Values{"handle": {h}}); w.Code != http.StatusSeeOther || strings.HasSuffix(w.Header().Get("Location"), "/orgs/equipo/agentes") {
			t.Fatalf("agente %s: %d %s", h, w.Code, w.Header().Get("Location"))
		}
	}
	w := e.cpost(t, "/orgs/equipo/agentes", url.Values{"handle": {"bot-d"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("cuarto agente: %d", w.Code)
	}
	b := expect(t, e.follow(t, w, w.Header().Get("Location")), 200, "El plan Gratis permite 3 agentes", "Ir a Plan y facturación.", `href="/orgs/equipo/facturacion"`)
	if strings.Contains(b, "\x1f") {
		t.Error("el separador del enlace no debe llegar al HTML")
	}
	if _, err := e.q.GetUserByHandle(context.Background(), "bot-d"); err == nil {
		t.Error("el agente rechazado no debe existir")
	}
	var denied int
	if err := e.pl.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action = 'quota.exceeded' AND result = 'denied'").Scan(&denied); err != nil || denied != 1 {
		t.Errorf("auditoría de la cuota: %d %v", denied, err)
	}
	// Y la auditoría de la organización lo cuenta con su nombre.
	expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, "Cuota del plan agotada")
}

// GET /api/v1/orgs/{org} suma el plan y el uso para quien tiene org.read.
func TestAPIDeOrganizacionConPlanYUso(t *testing.T) {
	e := newCloudEnv(t)
	e.login(t)
	w := e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"org.read", "user.read"}, "alcance": {"todos"}})
	tok := tokenRe.FindString(body(w))
	if tok == "" {
		t.Fatal("no apareció el token")
	}
	code, obj := e.api(t, "/api/v1/orgs/equipo", tok)
	if code != 200 {
		t.Fatalf("organización por la API: %d %v", code, obj)
	}
	plan, _ := obj["plan"].(map[string]any)
	usage, _ := obj["usage"].(map[string]any)
	if plan["key"] != "gratis" || plan["status"] != "activa" || plan["enforced"] != true {
		t.Fatalf("plan: %v", plan)
	}
	members, _ := usage["members"].(map[string]any)
	if num(members["limit"]) != 5 || num(members["used"]) != 1 || members["over_quota"] != false {
		t.Errorf("uso de miembros: %v", members)
	}
	storage, _ := usage["storage_mb"].(map[string]any)
	if num(storage["used"]) != 0 || num(storage["limit"]) != 5120 {
		t.Errorf("almacenamiento sin archivos: %v", storage)
	}
	// Sin org.read no sale: una persona ajena recibe 404 como siempre.
	if code, _ := e.api(t, "/api/v1/orgs/equipo", ""); code == 200 {
		t.Error("sin token no se ve la organización")
	}
}

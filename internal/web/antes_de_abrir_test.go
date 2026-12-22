package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/social"
	"jighub/internal/store"
)

func conLegal(c *config.Config) {
	c.LegalOwner, c.LegalAddress, c.LegalLaw = "Operadora de Prueba", "Calle Falsa 1", "Rige la ley de Pruebalandia."
}

// abrir es un navegador abriendo una página con su sesión.
func abrir(e *env, path string, cookie *http.Cookie, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func pideAceptar(t *testing.T, w *httptest.ResponseRecorder, back string) {
	t.Helper()
	if want := "/legal/aceptar?volver=" + url.QueryEscape(back); w.Code != http.StatusSeeOther || w.Header().Get("Location") != want {
		t.Fatalf("se esperaba pedir las condiciones (%s): %d %q", want, w.Code, w.Header().Get("Location"))
	}
}

// Sin responsable, dirección y ley nadie ve ni acepta condiciones, tampoco en la nube o con el registro abierto.
func TestAntesDeAbrirSinConfigurar(t *testing.T) {
	for name, opt := range map[string]func(*config.Config){
		"nada":     func(*config.Config) {},
		"a medias": func(c *config.Config) { c.LegalOwner, c.LegalAddress = "Operadora de Prueba", "Calle Falsa 1" },
	} {
		t.Run(name, func(t *testing.T) {
			p := newPuerta(t, "open", true, true, opt)
			for _, path := range []string{"/registro", "/entrar"} {
				page := expect(t, p.visit(t, path), 200)
				if strings.Contains(page, "aceptas") || strings.Contains(page, "/legal/") {
					t.Errorf("%s enseña condiciones sin configurar", path)
				}
			}
			p.signUp(t, "ana@example.com", "ana")
			if n := p.cuenta(t, `SELECT count(*) FROM terms_acceptances`); n != 0 {
				t.Fatalf("se registró una aceptación sin condiciones: %d", n)
			}
			for _, path := range []string{"/legal/condiciones", "/legal/privacidad", "/legal/aceptar", "/legal/abuso"} {
				if w := p.visit(t, path); w.Code != 404 {
					t.Errorf("%s: %d", path, w.Code)
				}
			}
			if w := abrir(p.env, "/proyectos", p.jar[auth.CookieName]); w.Code != 200 {
				t.Fatalf("sin condiciones no se detiene a nadie: %d", w.Code)
			}
		})
	}
}

// Crear una cuenta es aceptar las condiciones: la frase está junto al botón y la versión queda registrada.
func TestAntesDeAbrirAceptacionConCorreo(t *testing.T) {
	p := newPuerta(t, "open", true, true, conLegal)
	expect(t, p.visit(t, "/registro"), 200, "Al crear una cuenta aceptas", `href="/legal/condiciones"`, `href="/legal/privacidad"`)
	expect(t, p.visit(t, "/entrar"), 200, `href="/legal/condiciones"`)
	for path, word := range map[string]string{"/legal/condiciones": "Rige la ley de Pruebalandia.", "/legal/privacidad": "Qué guardamos"} {
		page := expect(t, p.visit(t, path), 200, word, "Operadora de Prueba", "Calle Falsa 1")
		if strings.Contains(strings.ToLower(page), "borrador") {
			t.Errorf("%s se presenta como borrador", path)
		}
	}
	for _, path := range []string{"/legal/otra", "/legal/abuso"} { // sin contacto de abuso no hay página de abuso
		if w := p.visit(t, path); w.Code != 404 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	p.signUp(t, "ana@example.com", "ana")
	ana := mustUser(t, p.env, "ana")
	if n := p.cuenta(t, `SELECT count(*) FROM terms_acceptances WHERE user_id = $1 AND via = 'correo' AND version = '2026-12-22' AND accepted_at IS NOT NULL`, ana.ID); n != 1 {
		t.Fatalf("aceptación registrada: %d", n)
	}
	if w := abrir(p.env, "/proyectos", p.jar[auth.CookieName]); w.Code != 200 {
		t.Fatalf("quien acaba de aceptar no vuelve a aceptar: %d", w.Code)
	}
}

// Con invitación también se acepta y se registra.
func TestAntesDeAbrirAceptacionConInvitacion(t *testing.T) {
	for name, opt := range map[string]func(*config.Config){"configuradas": conLegal, "sin configurar": func(*config.Config) {}} {
		t.Run(name, func(t *testing.T) {
			e := newCloudEnv(t, func(c *config.Config) { c.Signup, c.AbuseContact = "invite", "abuso@prueba.test" }, opt)
			p := &puerta{env: e, jar: map[string]*http.Cookie{}}
			ctx := context.Background()
			admin, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "jefa", DisplayName: "Jefa"})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
				t.Fatal(err)
			}
			admin.IsInstanceAdmin = true
			org, err := e.q.GetOrgBySlug(ctx, "equipo")
			if err != nil {
				t.Fatal(err)
			}
			token, _, err := accounts.New(e.pl, authz.New(e.q.(*store.Queries))).CreateInvitation(ctx, accounts.Caller{Actor: authz.ActorOf(admin)}, org, authz.RoleReader, "")
			if err != nil {
				t.Fatal(err)
			}
			page := expect(t, p.visit(t, "/invitacion/"+token), 200)
			w := register(t, p, "/invitacion/"+token+"/inicio", "/invitacion/"+token+"/fin", map[string]string{"handle": "eva"})
			if w.Code != 200 || p.jar[auth.CookieName] == nil {
				t.Fatalf("alta con invitación: %d %s", w.Code, w.Body.String())
			}
			var out struct{ Redirect string }
			_ = json.Unmarshal(w.Body.Bytes(), &out)
			n := p.cuenta(t, `SELECT count(*) FROM terms_acceptances WHERE via = 'invitacion'`)
			shown := strings.Contains(page, "Al crear una cuenta aceptas")
			if want := name == "configuradas"; (n == 1) != want || shown != want {
				t.Fatalf("%s: %d aceptaciones, frase %v", name, n, shown)
			}
			// El contacto de abuso no depende de las condiciones.
			expect(t, p.visit(t, "/legal/abuso"), 200, "abuso@prueba.test")
		})
	}
}

// proveedorFalso hace de GitHub: siempre vuelve con la misma persona y su correo verificado.
type proveedorFalso struct{}

func (proveedorFalso) Name() string  { return social.GitHub }
func (proveedorFalso) Label() string { return "GitHub" }
func (proveedorFalso) AuthURL(_ context.Context, _ string, st social.State) (string, error) {
	return "https://proveedor.test/autorizar?state=" + url.QueryEscape(st.State), nil
}
func (proveedorFalso) Profile(context.Context, string, string, social.State) (social.Profile, error) {
	return social.Profile{Provider: social.GitHub, Subject: "4242", Login: "nora", Name: "Nora", Email: "nora@example.com", EmailVerified: true}, nil
}

// El alta con GitHub o Google también acepta y queda registrada.
func TestAntesDeAbrirAceptacionConProveedor(t *testing.T) {
	for name, opt := range map[string]func(*config.Config){"configuradas": conLegal, "sin configurar": func(*config.Config) {}} {
		t.Run(name, func(t *testing.T) {
			p := newPuerta(t, "open", false, true, opt)
			p.srv.SetSocialForTest(proveedorFalso{})
			start := p.send(t, "/entrar/github", url.Values{})
			to, err := url.Parse(strings.TrimPrefix(start.Header().Get("Refresh"), "0;url="))
			if start.Code != 200 || err != nil {
				t.Fatalf("empezar: %d %v", start.Code, err)
			}
			back := p.visit(t, "/entrar/github/retorno?code=c&state="+url.QueryEscape(to.Query().Get("state")))
			if back.Code != 303 || p.jar[auth.CookieName] == nil {
				t.Fatalf("retorno: %d %s", back.Code, back.Header().Get("Location"))
			}
			n := p.cuenta(t, `SELECT count(*) FROM terms_acceptances WHERE via = 'proveedor'`)
			if want := name == "configuradas"; (n == 1) != want {
				t.Fatalf("%s: %d aceptaciones", name, n)
			}
			if w := abrir(p.env, "/proyectos", p.jar[auth.CookieName]); w.Code != 200 {
				t.Fatalf("recién creada no se le vuelve a pedir: %d %s", w.Code, w.Header().Get("Location"))
			}
		})
	}
}

// Las cuentas anteriores y el primer dueño aceptan en su siguiente entrada, sin quedarse sin nada de lo demás.
func TestAntesDeAbrirCuentasAnterioresYPrimerDueno(t *testing.T) {
	e := newCloudEnv(t, conLegal)
	ctx := context.Background()
	owner, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "duena", DisplayName: "Dueña"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: owner.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	// Una aceptación de una versión anterior no vale.
	if _, err := e.pl.Exec(ctx, `INSERT INTO terms_acceptances (user_id, version, via) VALUES ($1, '2000-01-01', 'correo')`, owner.ID); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, owner.ID)
	pideAceptar(t, abrir(e, "/proyectos", e.cookie), "/proyectos")
	if w := abrir(e, "/proyectos", e.cookie, "HX-Request", "true"); w.Header().Get("HX-Redirect") != "/legal/aceptar?volver=%2Fproyectos" {
		t.Fatalf("con htmx: %d %v", w.Code, w.Header())
	}
	for _, path := range []string{"/ajustes/seguridad", "/ajustes/tokens", "/dispositivo"} {
		if w := abrir(e, path, e.cookie); w.Code != 200 {
			t.Errorf("%s no espera a las condiciones: %d %s", path, w.Code, w.Header().Get("Location"))
		}
	}
	for _, path := range []string{"/api/v1/user", "/oauth/authorize"} {
		if w := abrir(e, path, e.cookie); strings.HasPrefix(w.Header().Get("Location"), "/legal/") {
			t.Errorf("%s no espera a las condiciones", path)
		}
	}
	expect(t, abrir(e, "/legal/aceptar?volver=%2Fproyectos", e.cookie), 200, "Al continuar aceptas", `value="/proyectos"`, `action="/salir"`)
	w := e.cpost(t, "/legal/aceptar", url.Values{"volver": {"//otro.example/x"}})
	if w.Code != 303 || w.Header().Get("Location") != "/para-mirar" {
		t.Fatalf("solo se vuelve a rutas propias: %d %q", w.Code, w.Header().Get("Location"))
	}
	if n := e.cuenta(t, `SELECT count(*) FROM terms_acceptances WHERE user_id = $1 AND via = 'al-entrar' AND version = '2026-12-22'`, owner.ID); n != 1 {
		t.Fatalf("aceptación registrada: %d", n)
	}
	if w := abrir(e, "/proyectos", e.cookie); w.Code != 200 {
		t.Fatalf("después de aceptar: %d", w.Code)
	}
}

// Las altas que hace una empresa (SSO al primer acceso y SCIM) aceptan en su siguiente entrada.
func TestAntesDeAbrirAltasDeEmpresa(t *testing.T) {
	t.Run("sso", func(t *testing.T) {
		e := newSSOEnv(t, conLegal)
		e.arm(t)
		e.idp.Subject = "sub-nora"
		e.idp.Claims["email"] = "nora@empresa.test"
		cb := e.flow(t, "/sso/"+ssoRef+"/entrar")
		ses := cookieOf(cb, auth.CookieName)
		if ses == nil {
			t.Fatalf("entrada SSO: %d %s", cb.Code, cb.Header().Get("Location"))
		}
		pideAceptar(t, abrir(e.env, "/orgs/equipo/proyectos", ses), "/orgs/equipo/proyectos")
	})
	t.Run("scim", func(t *testing.T) {
		e := newEnv(t, conLegal, registroPorInvitacion)
		e.login(t)
		tok := scimNewToken(t, e, "equipo", "Okta")
		alta := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],
			"userName":"bea@equipo.test","emails":[{"value":"bea@equipo.test","primary":true}],"active":true}`
		expect(t, scimDo(t, e, "POST", "/scim/v2/equipo/Users", tok, alta), 403, "tenga verificado")
		scimVerificarDominio(t, e, "equipo", "equipo.test")
		expect(t, scimDo(t, e, "POST", "/scim/v2/equipo/Users", tok, alta), 201)
		bea := mustUser(t, e, "bea")
		e.sessionFor(t, bea.ID)
		pideAceptar(t, abrir(e, "/proyectos", e.cookie), "/proyectos")
	})
}

// Suspender cierra la cuenta y sus agentes y esconde sus proyectos; levantarla lo devuelve.
func TestAntesDeAbrirSuspension(t *testing.T) {
	e := newCloudEnv(t)
	ctx := context.Background()
	admin, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "jefa", DisplayName: "Jefa"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	mala, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "mala", DisplayName: "Mala"})
	if err != nil {
		t.Fatal(err)
	}
	svc := accounts.New(e.pl, authz.New(e.q.(*store.Queries)))
	svc.OpenOrgCreation = true
	if err := svc.CreatePersonalSpace(ctx, mala, ""); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE organizations SET private = false WHERE slug = 'mala'`,
		`INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'web', 'web', 'mala-web', 'public' FROM organizations WHERE slug = 'mala'`,
		`INSERT INTO users (handle, display_name, kind, responsible_user_id) SELECT 'mala-bot', 'Bot', 'agent', id FROM users WHERE handle = 'mala'`,
		`INSERT INTO sessions (token_hash, user_id, expires_at) SELECT '\x01'::bytea, id, now() + interval '1 day' FROM users WHERE handle = 'mala'`,
	} {
		if _, err := e.pl.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	count := func(q string, want int) {
		t.Helper()
		if n := e.cuenta(t, q); n != want {
			t.Errorf("%s = %d, se esperaba %d", q, n, want)
		}
	}
	// Quien no administra no puede.
	e.sessionFor(t, mala.ID)
	if w := e.cpost(t, "/moderacion/suspender", url.Values{"cuenta": {"jefa"}, "motivo": {"x"}}); w.Code != 404 {
		t.Fatalf("sin ser admin: %d", w.Code)
	}
	e.sessionFor(t, admin.ID)
	expect(t, e.get(t, "/moderacion?suspender=mala"), 200, "Suspender una cuenta", `value="mala"`)
	w := e.cpost(t, "/moderacion/suspender", url.Values{"cuenta": {"@mala"}, "motivo": {"spam masivo"}})
	expect(t, e.follow(t, w, "/moderacion"), 200, "Cuenta @mala suspendida", "spam masivo", "Levantar")
	count(`SELECT count(*) FROM users WHERE handle IN ('mala', 'mala-bot') AND disabled_at IS NOT NULL`, 2)
	count(`SELECT count(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.handle = 'mala'`, 0)
	count(`SELECT count(*) FROM projects WHERE slug = 'web' AND visibility = 'private'`, 1)
	count(`SELECT count(*) FROM organizations WHERE slug = 'mala' AND private`, 1)
	// Desde Cuentas no se reactiva.
	w = e.cpost(t, "/admin/cuentas/mala/reactivar", url.Values{})
	expect(t, e.follow(t, w, "/admin/cuentas"), 200, "levántala desde Moderación")
	count(`SELECT count(*) FROM users WHERE handle = 'mala' AND disabled_at IS NOT NULL`, 1)
	// A quien administra no se le suspende.
	w = e.cpost(t, "/moderacion/suspender", url.Values{"cuenta": {"jefa"}, "motivo": {"x"}})
	expect(t, e.follow(t, w, "/moderacion"), 200, "quítale antes el cargo")

	w = e.cpost(t, "/moderacion/suspensiones/mala/levantar", url.Values{})
	expect(t, e.follow(t, w, "/moderacion"), 200, "levantada")
	count(`SELECT count(*) FROM users WHERE handle IN ('mala', 'mala-bot') AND disabled_at IS NULL`, 2)
	count(`SELECT count(*) FROM projects WHERE slug = 'web' AND visibility = 'public'`, 1)
	count(`SELECT count(*) FROM organizations WHERE slug = 'mala' AND NOT private`, 1)
	count(`SELECT count(*) FROM account_suspensions`, 0)
}

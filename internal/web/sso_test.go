package web_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/sso"
	"jighub/internal/sso/ssotest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// ssoDNS es el DNS falso con el que se verifican los dominios: nombre -> registros TXT.
type ssoDNS map[string][]string

func (d ssoDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := d[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// ssoEnv es un servidor de jighub con el SSO listo para hablar con un proveedor OIDC falso (httptest en 127.0.0.1).
type ssoEnv struct {
	*env
	idp *ssotest.Provider
	dns ssoDNS
	n   atomic.Int64
}

// ssoRef es el identificador opaco de la organización de las pruebas: con él van sus rutas /sso/….
const ssoRef = "f00dfacef00dfacef00dfacef00dface"

func newSSOEnv(t *testing.T, opts ...func(*config.Config)) *ssoEnv {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir(), SSOAllowPrivate: true,
		// Ana configura el SSO como dueña, no como administradora de la instalación: con el registro cerrado su SSO no daría de alta a nadie.
		Signup: auth.SignupInvite}
	for _, o := range opts {
		o(&cfg)
	}
	srv, err := web.New(context.Background(), cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	if _, err := pool.Exec(context.Background(), `UPDATE organizations SET sso_ref = $1 WHERE slug = 'equipo'`, ssoRef); err != nil {
		t.Fatal(err)
	}
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	dns := ssoDNS{}
	srv.SetSSOResolver(dns)
	return &ssoEnv{env: &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}, idp: ssotest.New(t), dns: dns}
}

// do hace una petición como una persona distinta cada vez (otra IP), para que el límite de intentos no estorbe.
func (e *ssoEnv) do(t *testing.T, method, path string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if method == http.MethodPost {
		r = httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
	} else {
		r = httptest.NewRequest(method, origin+path, nil)
	}
	n := e.n.Add(1)
	r.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:4000", (n>>16)&255, (n>>8)&255, n&255)
	for _, c := range cookies {
		if c != nil {
			r.AddCookie(c)
		}
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// cookieOf devuelve la cookie con valor que dejó la respuesta (nil si no puso ninguna o la borró).
func cookieOf(w *httptest.ResponseRecorder, name string) *http.Cookie {
	var out *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == name && c.Value != "" {
			out = c
		}
	}
	return out
}

// flashGet hace un GET llevando el aviso de una sola vez que dejó la respuesta anterior.
func (e *ssoEnv) flashGet(t *testing.T, prev *httptest.ResponseRecorder, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, http.MethodGet, path, nil, append(cookies, cookieOf(prev, "jighub_aviso"))...)
}

// flow recorre la entrada completa: abre `start`, «entra» en el proveedor falso como lo haría el navegador y vuelve al
// callback con la cookie de la ceremonia. Devuelve la respuesta del callback.
func (e *ssoEnv) flow(t *testing.T, start string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	cb, _ := e.flowParts(t, start, cookies...)
	return cb
}

// flowParts es flow, y además devuelve la dirección de retorno con la que volvió el proveedor (para repetirla).
func (e *ssoEnv) flowParts(t *testing.T, start string, cookies ...*http.Cookie) (*httptest.ResponseRecorder, string) {
	t.Helper()
	w := e.empezar(t, start, cookies...)
	loc, cer := hacia(t, w)
	if !strings.HasPrefix(loc, e.idp.Issuer()+"/authorize?") {
		t.Fatalf("empezar %s: %d %s", start, w.Code, loc)
	}
	if !cer.HttpOnly {
		t.Fatal("la ceremonia viaja en una cookie HttpOnly")
	}
	au, _ := url.Parse(loc)
	if got := au.Query().Get("redirect_uri"); got != origin+"/sso/"+ssoRef+"/callback" {
		t.Fatalf("redirect_uri: %s", got)
	}
	back, err := url.Parse(e.idp.Authorize(t, loc))
	if err != nil {
		t.Fatal(err)
	}
	return e.do(t, http.MethodGet, back.RequestURI(), nil, append(cookies, cer)...), back.RequestURI()
}

func (e *ssoEnv) ssoForm() url.Values {
	return url.Values{"nombre": {"Okta de Acme"}, "emisor": {e.idp.Issuer()}, "client_id": {e.idp.ClientID}, "client_secret": {e.idp.Secret},
		"dominio": {"empresa.test"}, "rol": {"contributor"}, "alta": {"si"}, "amr": {"mfa"}, "horas": {"168"}}
}

func (e *ssoEnv) conn(t *testing.T) store.SsoConnection {
	t.Helper()
	c, err := e.q.GetSSOConnectionOfOrg(context.Background(), mustOrg(t, e.env).ID)
	if err != nil {
		t.Fatalf("la conexión SSO: %v", err)
	}
	return c
}

func (e *ssoEnv) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pl.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *ssoEnv) audited(t *testing.T, action string) int {
	t.Helper()
	return e.count(t, `SELECT count(*) FROM audit_events WHERE action = $1`, action)
}

// arm deja la organización con el SSO activo, por la web como lo haría su dueño: dominio, TXT, verificación, conexión,
// entrada de prueba y activación. Ana (dueña) queda con su sesión normal en e.cookie.
func (e *ssoEnv) arm(t *testing.T) {
	t.Helper()
	e.login(t)
	ana := e.cookie
	org := mustOrg(t, e.env)
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/dominios", url.Values{"dominio": {"Empresa.TEST"}}, ana), 303)
	doms, err := e.q.ListOrgDomains(context.Background(), org.ID)
	if err != nil || len(doms) != 1 || doms[0].Domain != "empresa.test" {
		t.Fatalf("dominios: %+v %v", doms, err)
	}
	e.dns[sso.ChallengeHost("empresa.test")] = []string{sso.ChallengeValue(doms[0].Token)}
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/dominios/"+doms[0].ID.String()+"/verificar", url.Values{}, ana), 303)
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso", e.ssoForm(), ana), 303)
	if c := e.conn(t); c.State != "draft" || len(c.AllowedDomains) != 1 {
		t.Fatalf("la conexión nace en borrador con su dominio: %+v", c)
	}
	test := e.flow(t, "/sso/"+ssoRef+"/entrar?prueba=1", ana)
	if test.Code != 303 || test.Header().Get("Location") != "/orgs/equipo/seguridad/sso" {
		t.Fatalf("entrada de prueba: %d %s", test.Code, test.Header().Get("Location"))
	}
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/activar", url.Values{}, ana), 303)
	if c := e.conn(t); c.State != "active" {
		t.Fatalf("la conexión debe quedar activa: %+v", c)
	}
}

func TestSSOPantallaDeAjustesYActivacion(t *testing.T) {
	e := newSSOEnv(t)
	e.login(t)
	ana := e.cookie
	ctx := context.Background()
	org := mustOrg(t, e.env)

	// Sin nada: la pantalla explica qué falta y la pestaña Seguridad enlaza a ella.
	expect(t, e.get(t, "/orgs/equipo/seguridad"), 200, "Configurar inicio de sesión único")
	expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, "Inicio de sesión único", "Sin configurar", "Todavía no hay dominios",
		`data-copiar="`+origin+"/sso/"+ssoRef+`/callback"`, "registra esta dirección de retorno")

	// Solo dueños: un lector ni ve la pantalla ni puede cambiar nada.
	reader := e.addUser(t, "lola", "reader", false)
	lola := e.loginAs(t, reader.Handle)
	expect(t, e.do(t, "GET", "/orgs/equipo/seguridad/sso", nil, lola), 404)
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/dominios", url.Values{"dominio": {"lola.test"}}, lola), 404)
	if n := e.count(t, `SELECT count(*) FROM org_domains`); n != 0 {
		t.Fatalf("un lector no reclama dominios: %d", n)
	}

	// Un dominio mal escrito se rechaza con un aviso; uno bueno queda pendiente con su registro TXT a la vista.
	bad := e.do(t, "POST", "/orgs/equipo/seguridad/sso/dominios", url.Values{"dominio": {"http://empresa.test/x"}}, ana)
	expect(t, bad, 303)
	expect(t, e.flashGet(t, bad, "/orgs/equipo/seguridad/sso", ana), 200, "Escribe un dominio como empresa.com")
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/dominios", url.Values{"dominio": {"empresa.test"}}, ana), 303)
	doms, _ := e.q.ListOrgDomains(ctx, org.ID)
	if len(doms) != 1 || doms[0].VerifiedAt.Valid {
		t.Fatalf("dominio pendiente: %+v", doms)
	}
	page := expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, "empresa.test", "Pendiente", "_jighub-challenge.empresa.test", "TXT", sso.ChallengeValue(doms[0].Token))
	if strings.Contains(page, "Todavía no hay dominios") {
		t.Error("ya hay un dominio")
	}

	// Sin el registro publicado, verificar avisa y no verifica; con el registro, verifica.
	verify := "/orgs/equipo/seguridad/sso/dominios/" + doms[0].ID.String() + "/verificar"
	w := e.do(t, "POST", verify, url.Values{}, ana)
	expect(t, w, 303)
	expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Todavía no vemos el registro TXT")
	if d, _ := e.q.GetOrgDomain(ctx, store.GetOrgDomainParams{ID: doms[0].ID, OrgID: org.ID}); d.VerifiedAt.Valid {
		t.Fatal("sin TXT no se verifica")
	}
	e.dns[sso.ChallengeHost("empresa.test")] = []string{"v=spf1 -all", "jighub-verification=" + "otro-token"}
	expect(t, e.do(t, "POST", verify, url.Values{}, ana), 303)
	if d, _ := e.q.GetOrgDomain(ctx, store.GetOrgDomainParams{ID: doms[0].ID, OrgID: org.ID}); d.VerifiedAt.Valid {
		t.Fatal("un TXT con otro token no verifica")
	}
	e.dns[sso.ChallengeHost("empresa.test")] = []string{sso.ChallengeValue(doms[0].Token)}
	w = e.do(t, "POST", verify, url.Values{}, ana)
	expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Dominio verificado", "Verificado")

	// Otra organización no puede quedarse con un dominio ya verificado.
	other, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateOrgDomain(ctx, store.CreateOrgDomainParams{OrgID: other.ID, Domain: "empresa.test", Token: sso.NewToken()}); err != nil {
		t.Fatal(err)
	}
	od, _ := e.q.ListOrgDomains(ctx, other.ID)
	if n, err := e.q.VerifyOrgDomain(ctx, od[0].ID); err == nil && n == 1 {
		t.Fatal("un dominio solo lo tiene verificado una organización de la instalación")
	}

	// Admitir un dominio sin verificar no se deja.
	f := e.ssoForm()
	f.Set("dominio", "sinverificar.test")
	// Un dato mal escrito vuelve a mostrar el formulario con lo escrito y el motivo, sin perderlo.
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso", f, ana), 200, "no está verificado", "Okta de Acme", e.idp.ClientID)
	if _, err := e.q.GetSSOConnectionOfOrg(ctx, org.ID); err == nil {
		t.Fatal("no debe haberse guardado la conexión")
	}

	// «Probar el proveedor»: descubrimiento sin guardar nada; una dirección con usuario y clave se rechaza.
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/probar", e.ssoForm(), ana), 200, "El proveedor responde como un OIDC válido", "PKCE (S256)", e.idp.Issuer()+"/token")
	badIssuer := e.ssoForm()
	badIssuer.Set("emisor", "https://usuario:clave@idp.example.com")
	if b := expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/probar", badIssuer, ana), 200); strings.Contains(b, "El proveedor responde como un OIDC válido") {
		t.Error("un emisor con credenciales no se prueba")
	}
	if _, err := e.q.GetSSOConnectionOfOrg(ctx, org.ID); err == nil {
		t.Fatal("probar no guarda")
	}

	// Probar cambia solo el resultado: recargar la página vaciaría el secreto recién escrito.
	expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, `hx-post="/orgs/equipo/seguridad/sso/probar"`, `hx-target="#sso-probe"`, `id="sso-probe"`)

	// Guardar: nace en borrador y el secreto nunca vuelve a la página (ni en el formulario ni en la auditoría).
	w = e.do(t, "POST", "/orgs/equipo/seguridad/sso", e.ssoForm(), ana)
	page = expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Conexión guardada", "Borrador", "Okta de Acme", "Sin probar", "Ya hay uno guardado",
		`data-copiar="`+origin+"/sso/"+ssoRef+`/callback"`, `data-copiar="`+origin+"/sso/"+ssoRef+`/entrar?clave=`)
	if strings.Contains(page, e.idp.Secret) {
		t.Fatal("el secreto del cliente no debe aparecer en la página")
	}
	conn := e.conn(t)
	if strings.Contains(string(conn.ClientSecretSealed), e.idp.Secret) {
		t.Fatal("el secreto se guarda cifrado")
	}
	if n := e.count(t, `SELECT count(*) FROM audit_events WHERE action = 'sso.connection.created' AND detail::text LIKE '%' || $1 || '%'`, e.idp.Secret); n != 0 {
		t.Fatal("la auditoría no debe llevar el secreto")
	}
	if conn.DefaultRole != "contributor" || !conn.JitEnabled || len(conn.AcceptedAmr) != 1 || conn.AcceptedAmr[0] != "mfa" || conn.SessionHours != 168 {
		t.Fatalf("la conexión guardada: %+v", conn)
	}

	// El rol del alta nunca es dueño.
	f = e.ssoForm()
	f.Set("rol", "owner")
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso", f, ana), 200, "un dueño lo nombra otro dueño")

	// Activar exige una entrada de prueba que haya salido bien; el botón sale apagado y la ruta lo rechaza igual.
	expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, "Hacer una entrada de prueba", "Activar la conexión", "disabled")
	w = e.do(t, "POST", "/orgs/equipo/seguridad/sso/activar", url.Values{}, ana)
	expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Prueba la conexión antes de activarla")
	if e.conn(t).State != "draft" {
		t.Fatal("sin prueba no se activa")
	}
	// Y no se puede exigir con la conexión en borrador.
	w = e.do(t, "POST", "/orgs/equipo/seguridad/sso/exigir", url.Values{"exigir": {"si"}}, ana)
	expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Activa la conexión antes de exigir")

	// La entrada de prueba no crea cuentas ni sesiones; solo anota que salió bien.
	users := e.count(t, `SELECT count(*) FROM users`)
	sessions := e.count(t, `SELECT count(*) FROM sessions`)
	test := e.flow(t, "/sso/"+ssoRef+"/entrar?prueba=1", ana)
	if test.Code != 303 || test.Header().Get("Location") != "/orgs/equipo/seguridad/sso" {
		t.Fatalf("entrada de prueba: %d %s", test.Code, test.Header().Get("Location"))
	}
	expect(t, e.flashGet(t, test, "/orgs/equipo/seguridad/sso", ana), 200, "Prueba superada", "ana@empresa.test", "dominio empresa.test", "Probada")
	if e.count(t, `SELECT count(*) FROM users`) != users || e.count(t, `SELECT count(*) FROM sessions`) != sessions {
		t.Fatal("la entrada de prueba no crea cuentas ni sesiones")
	}
	// «Probar el proveedor» y la entrada de prueba se anotan con la misma acción; el detalle dice cuál fue.
	tested := func(kind string) int {
		return e.count(t, `SELECT count(*) FROM audit_events WHERE action = 'sso.connection.tested' AND detail->>'prueba' = $1`, kind)
	}
	if !e.conn(t).TestedAt.Valid || tested("entrada") != 1 || tested("descubrimiento") != 1 {
		t.Fatal("la prueba queda anotada y auditada")
	}
	// La entrada de prueba es solo de dueños: quien no lo es recibe un 404, como si no existiera.
	expect(t, e.do(t, "GET", "/sso/"+ssoRef+"/entrar?prueba=1", nil, lola), 404)
	expect(t, e.do(t, "GET", "/sso/"+ssoRef+"/entrar?prueba=1", nil), 404)

	// Cambiar el cliente borra la prueba; con la conexión activa no se deja cambiarlo (más abajo).
	f = e.ssoForm()
	f.Set("client_id", "otro-cliente")
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso", f, ana), 303)
	if e.conn(t).TestedAt.Valid {
		t.Fatal("cambiar el cliente borra la prueba")
	}
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso", e.ssoForm(), ana), 303)
	e.flow(t, "/sso/"+ssoRef+"/entrar?prueba=1", ana)
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/activar", url.Values{}, ana), 303)
	if e.conn(t).State != "active" || e.audited(t, "sso.connection.activated") != 1 {
		t.Fatal("activa y auditada")
	}
	expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, "Activa", "Desactivar", "Quién ha entrado por esta conexión")
	f = e.ssoForm()
	f.Set("client_id", "otro-cliente")
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso", f, ana), 200, "Desactiva la conexión antes de cambiar el cliente", "otro-cliente")

	// Desactivar y volver a activar; borrar se lleva las identidades de la conexión.
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/desactivar", url.Values{}, ana), 303)
	if e.conn(t).State != "draft" {
		t.Fatal("desactivada queda en borrador")
	}
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/borrar", url.Values{}, ana), 303)
	if _, err := e.q.GetSSOConnectionOfOrg(ctx, org.ID); err == nil {
		t.Fatal("la conexión se borró")
	}
	expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, "Sin configurar")
	for _, a := range []string{"sso.connection.created", "sso.connection.deactivated", "sso.connection.deleted", "sso.domain.added", "sso.domain.verified"} {
		if e.audited(t, a) == 0 {
			t.Errorf("falta %s en la auditoría", a)
		}
	}
}

func TestSSOEntradaYAltaAlPrimerAcceso(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	// La instalación de una sola empresa: la conexión es de quien la administra y su SSO abre la cuenta entera.
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	ctx := context.Background()

	// El botón de la pantalla de entrada aparece cuando hay una conexión activa y lleva a pedir el correo.
	expect(t, e.do(t, "GET", "/entrar", nil), 200, "Entrar con SSO", "/sso/entrar")
	expect(t, e.do(t, "GET", "/sso/entrar", nil), 200, "Entrar con inicio de sesión único", "Correo de trabajo")

	// Un correo sin organización, o un texto que no es un correo, se explica sin revelar nada más.
	w := e.do(t, "POST", "/sso/entrar", url.Values{"correo": {"alguien@desconocida.test"}})
	expect(t, w, 200, "Ninguna organización tiene activado el inicio de sesión único para desconocida.test")
	expect(t, e.do(t, "POST", "/sso/entrar", url.Values{"correo": {"no es un correo"}}), 200, "Escribe tu correo de trabajo")
	// Un correo del dominio verificado empieza la entrada de su organización: va directo a su proveedor, con su ceremonia.
	w = e.do(t, "POST", "/sso/entrar", url.Values{"correo": {"Nora@Empresa.test"}})
	if to := salida(t, w); !strings.HasPrefix(to, e.idp.Issuer()+"/authorize?") || cookieOf(w, auth.CeremonyCookie) == nil {
		t.Fatalf("buscar por dominio: %s", to)
	}

	// Primera entrada de alguien sin cuenta: se crea la cuenta, entra en la organización con el rol de la conexión y abre sesión.
	e.idp.Subject = "sub-nora"
	e.idp.Claims["email"] = "nora@empresa.test"
	e.idp.Claims["name"] = "Nora Ejemplo"
	cb := e.flow(t, "/sso/"+ssoRef+"/entrar")
	if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/orgs/equipo/proyectos" {
		t.Fatalf("callback: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	ses := cookieOf(cb, auth.CookieName)
	if ses == nil || !ses.HttpOnly {
		t.Fatal("debe abrirse una sesión con cookie HttpOnly")
	}
	if c := cookieOf(cb, auth.CeremonyCookie); c != nil {
		t.Fatal("la cookie de la ceremonia se borra al terminar")
	}
	nora, err := e.q.GetUserByHandle(ctx, "nora")
	if err != nil {
		t.Fatalf("la cuenta nueva: %v", err)
	}
	if role, _ := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: mustOrg(t, e.env).ID, UserID: nora.ID}); role != "contributor" {
		t.Fatalf("rol del alta: %q", role)
	}
	expect(t, e.flashGet(t, cb, "/orgs/equipo/proyectos", ses), 200, "Creamos tu cuenta en jighub")
	if e.count(t, `SELECT count(*) FROM sessions WHERE user_id = $1 AND sso_connection_id IS NOT NULL`, nora.ID) != 1 {
		t.Fatal("la sesión queda marcada como SSO")
	}
	if e.audited(t, "sso.jit") != 1 || e.audited(t, "sso.login") != 1 {
		t.Fatal("el alta y la entrada se auditan")
	}
	// En Ajustes → Seguridad la identidad se llama por su conexión y organización.
	expect(t, e.do(t, "GET", "/ajustes/seguridad", nil, ses), 200, "Okta de Acme")

	// Segunda entrada: la misma cuenta, sin alta ni aviso de bienvenida.
	cb = e.flow(t, "/sso/"+ssoRef+"/entrar")
	if cb.Code != 303 || cookieOf(cb, auth.CookieName) == nil {
		t.Fatalf("segunda entrada: %d", cb.Code)
	}
	if e.count(t, `SELECT count(*) FROM users WHERE handle = 'nora'`) != 1 || e.audited(t, "sso.jit") != 1 {
		t.Fatal("no se vuelve a dar de alta")
	}

	// Un correo del dominio verificado pero con «alta automática» apagada no entra si no es miembro.
	conn := e.conn(t)
	if _, err := e.pl.Exec(ctx, `UPDATE sso_connections SET jit_enabled = false WHERE id = $1`, conn.ID); err != nil {
		t.Fatal(err)
	}
	e.idp.Subject = "sub-otro"
	e.idp.Claims["email"] = "otro@empresa.test"
	cb = e.flow(t, "/sso/"+ssoRef+"/entrar")
	if cb.Code != 303 || cb.Header().Get("Location") != "/entrar" || cookieOf(cb, auth.CookieName) != nil {
		t.Fatalf("sin alta automática: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	expect(t, e.flashGet(t, cb, "/entrar"), 200, "el alta automática está apagada")
	if _, err := e.q.GetUserByHandle(ctx, "otro"); err == nil {
		t.Fatal("no debe crearse la cuenta")
	}
}

func TestSSORechazosEnLaWeb(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	ctx := context.Background()
	e.idp.Subject = "sub-malo"
	e.idp.Claims["email"] = "malo@empresa.test"
	users := e.count(t, `SELECT count(*) FROM users`)
	failed := e.audited(t, "sso.login.failed")

	// rechazada comprueba el patrón común de un rechazo: vuelve a /entrar con un aviso, sin sesión, sin cuenta nueva y auditado.
	rechazada := func(t *testing.T, cb *httptest.ResponseRecorder, why string) {
		t.Helper()
		if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/entrar" {
			t.Fatalf("%d %s", cb.Code, cb.Header().Get("Location"))
		}
		if cookieOf(cb, auth.CookieName) != nil {
			t.Fatal("no debe abrirse sesión")
		}
		if e.count(t, `SELECT count(*) FROM users`) != users {
			t.Fatal("no debe crearse una cuenta")
		}
		failed++
		if got := e.audited(t, "sso.login.failed"); got != failed {
			t.Fatalf("sso.login.failed: %d, se esperaba %d", got, failed)
		}
		if why != "" {
			expect(t, e.flashGet(t, cb, "/entrar"), 200, why)
		}
	}
	// tras deja el proveedor como estaba.
	reset := func() {
		e.idp.Tamper, e.idp.WrongNonce = nil, false
		e.idp.Subject = "sub-malo"
		e.idp.Claims["email"], e.idp.Claims["email_verified"] = "malo@empresa.test", true
	}

	t.Run("state ajeno", func(t *testing.T) {
		w := e.do(t, "GET", "/sso/"+ssoRef+"/entrar", nil)
		cer := cookieOf(w, auth.CeremonyCookie)
		rechazada(t, e.do(t, "GET", "/sso/"+ssoRef+"/callback?code=abc&state=otro", nil, cer), "no corresponde a tu petición")
	})
	t.Run("sin la cookie de la ceremonia", func(t *testing.T) {
		w := e.do(t, "GET", "/sso/"+ssoRef+"/entrar", nil)
		st, _ := url.Parse(w.Header().Get("Location"))
		rechazada(t, e.do(t, "GET", "/sso/"+ssoRef+"/callback?code=abc&state="+st.Query().Get("state"), nil), "")
	})
	t.Run("la ceremonia sirve una sola vez", func(t *testing.T) {
		defer reset()
		e.idp.Subject, e.idp.Claims["email"] = "sub-replay", "replay@empresa.test"
		loc, cer := hacia(t, e.empezar(t, "/sso/"+ssoRef+"/entrar"))
		back, _ := url.Parse(e.idp.Authorize(t, loc))
		first := e.do(t, "GET", back.RequestURI(), nil, cer)
		if first.Code != 303 || cookieOf(first, auth.CookieName) == nil {
			t.Fatalf("la primera vez entra: %d", first.Code)
		}
		users++                      // la primera vez dio de alta a «replay»
		e.srv.ForgetReturnsForTest() // pasados los segundos en que una petición repetida recibe la misma respuesta
		rechazada(t, e.do(t, "GET", back.RequestURI(), nil, cer), "")
	})
	t.Run("el proveedor devuelve un error", func(t *testing.T) {
		w := e.do(t, "GET", "/sso/"+ssoRef+"/entrar", nil)
		cer := cookieOf(w, auth.CeremonyCookie)
		au, _ := url.Parse(w.Header().Get("Location"))
		rechazada(t, e.do(t, "GET", "/sso/"+ssoRef+"/callback?error=access_denied&state="+au.Query().Get("state"), nil, cer), "access_denied")
	})
	t.Run("sin código", func(t *testing.T) {
		w := e.do(t, "GET", "/sso/"+ssoRef+"/entrar", nil)
		cer := cookieOf(w, auth.CeremonyCookie)
		au, _ := url.Parse(w.Header().Get("Location"))
		rechazada(t, e.do(t, "GET", "/sso/"+ssoRef+"/callback?state="+au.Query().Get("state"), nil, cer), "Falta el código")
	})
	t.Run("nonce distinto", func(t *testing.T) {
		defer reset()
		e.idp.WrongNonce = true
		rechazada(t, e.flow(t, "/sso/"+ssoRef+"/entrar"), "")
	})
	t.Run("audiencia mala", func(t *testing.T) {
		defer reset()
		e.idp.Tamper = func(c jwt.MapClaims) { c["aud"] = "otra-app" }
		rechazada(t, e.flow(t, "/sso/"+ssoRef+"/entrar"), "")
	})
	t.Run("emisor malo", func(t *testing.T) {
		defer reset()
		e.idp.Tamper = func(c jwt.MapClaims) { c["iss"] = "https://otro.example" }
		rechazada(t, e.flow(t, "/sso/"+ssoRef+"/entrar"), "")
	})
	t.Run("id_token vencido", func(t *testing.T) {
		defer reset()
		e.idp.Tamper = func(c jwt.MapClaims) { c["exp"] = 1 }
		rechazada(t, e.flow(t, "/sso/"+ssoRef+"/entrar"), "")
	})
	t.Run("dominio que la conexión no admite", func(t *testing.T) {
		defer reset()
		e.idp.Claims["email"] = "malo@otra.test"
		rechazada(t, e.flow(t, "/sso/"+ssoRef+"/entrar"), "dominio verificado")
	})
	t.Run("correo no verificado por el proveedor", func(t *testing.T) {
		defer reset()
		e.idp.Claims["email_verified"] = false
		rechazada(t, e.flow(t, "/sso/"+ssoRef+"/entrar"), "no está verificado")
	})
	t.Run("el dominio dejó de estar verificado", func(t *testing.T) {
		defer reset()
		if _, err := e.pl.Exec(ctx, `UPDATE org_domains SET verified_at = NULL`); err != nil {
			t.Fatal(err)
		}
		defer e.pl.Exec(ctx, `UPDATE org_domains SET verified_at = now()`)
		rechazada(t, e.flow(t, "/sso/"+ssoRef+"/entrar"), "dominio verificado")
	})
	t.Run("cuenta con ese correo que no vinculó", func(t *testing.T) {
		defer reset()
		mail := "malo@empresa.test"
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "ya-existia", DisplayName: "Ya existía"})
		if err != nil {
			t.Fatal(err)
		}
		users++
		if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: u.ID, Email: &mail}); err != nil {
			t.Fatal(err)
		}
		rechazada(t, e.flow(t, "/sso/"+ssoRef+"/entrar"), "Ya existe una cuenta de jighub con ese correo: entra con ella y vuelve a abrir «Entrar con SSO» para vincularla.")
		if _, err := e.q.GetIdentity(ctx, store.GetIdentityParams{Provider: auth.SSOProvider(e.conn(t).ID), Subject: "sub-malo"}); err == nil {
			t.Fatal("no se vincula por coincidencia de correo")
		}
	})
	t.Run("el secreto del cliente es otro", func(t *testing.T) {
		defer reset()
		conn := e.conn(t)
		if _, err := e.pl.Exec(ctx, `UPDATE sso_connections SET client_secret_sealed = $2 WHERE id = $1`, conn.ID, []byte("no es un secreto sellado")); err != nil {
			t.Fatal(err)
		}
		defer e.pl.Exec(ctx, `UPDATE sso_connections SET client_secret_sealed = $2 WHERE id = $1`, conn.ID, conn.ClientSecretSealed)
		w := e.do(t, "GET", "/sso/"+ssoRef+"/entrar", nil)
		if w.Code != 303 || w.Header().Get("Location") != "/entrar" {
			t.Fatalf("con el secreto ilegible no se empieza: %d %s", w.Code, w.Header().Get("Location"))
		}
		failed++
	})
	t.Run("conexión en borrador", func(t *testing.T) {
		conn := e.conn(t)
		if _, err := e.pl.Exec(ctx, `UPDATE sso_connections SET state = 'draft' WHERE id = $1`, conn.ID); err != nil {
			t.Fatal(err)
		}
		defer e.pl.Exec(ctx, `UPDATE sso_connections SET state = 'active' WHERE id = $1`, conn.ID)
		w := e.do(t, "GET", "/sso/"+ssoRef+"/entrar", nil)
		if w.Code != 303 || w.Header().Get("Location") != "/entrar" {
			t.Fatalf("en borrador no se entra: %d %s", w.Code, w.Header().Get("Location"))
		}
		if strings.Contains(w.Header().Get("Location"), e.idp.Issuer()) {
			t.Fatal("no debe mandar al proveedor")
		}
		failed++
		expect(t, e.flashGet(t, w, "/entrar"), 200, "no está activo")
		// Tampoco aparece el botón ni resuelve el dominio.
		if b := expect(t, e.do(t, "GET", "/entrar", nil), 200); strings.Contains(b, "/sso/entrar") {
			t.Error("sin conexiones activas no se ofrece «Entrar con SSO»")
		}
		expect(t, e.do(t, "POST", "/sso/entrar", url.Values{"correo": {"ana@empresa.test"}}), 200, "Ninguna organización tiene activado")
	})
	t.Run("organización inexistente o sin conexión: el mismo 404", func(t *testing.T) {
		if _, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "sinsso", Name: "Sin SSO"}); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"/sso/no-existe/entrar", "/sso/sinsso/entrar", "/sso/no-existe/callback", "/sso/sinsso/callback"} {
			if w := e.do(t, "GET", p, nil); w.Code != 404 {
				t.Errorf("%s: %d", p, w.Code)
			}
		}
	})
	if e.audited(t, "sso.login.failed") < failed {
		t.Error("cada rechazo debe quedar en la auditoría")
	}
}

// Quien ya entró vincula su cuenta con el SSO; con «exigir SSO» solo abren la organización las sesiones SSO recientes.
func TestSSOVincularYExigir(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	ana := e.cookie
	ctx := context.Background()
	org := mustOrg(t, e.env)
	e.idp.Subject = "sub-ana"
	e.idp.Claims["email"] = "ana@empresa.test"

	// Ana (dueña, sesión normal) no puede exigirlo sin haber entrado ella con SSO: se quedaría fuera.
	page := expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, "Para encenderlo tienes que haber entrado tú con inicio de sesión único")
	if !strings.Contains(page, "Exigirlo a todos los miembros") {
		t.Error("falta el botón de exigir")
	}
	w := e.do(t, "POST", "/orgs/equipo/seguridad/sso/exigir", url.Values{"exigir": {"si"}}, ana)
	expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "tienes que haber entrado tú con SSO")
	if mustOrg(t, e.env).RequireSso {
		t.Fatal("no se exige")
	}

	// Ana vincula su cuenta desde su sesión (pantalla «Vincular»): no se abre otra sesión, la actual pasa a ser SSO.
	sessions := e.count(t, `SELECT count(*) FROM sessions`)
	cb := e.vincular(t, ana)
	if cb.Code != 303 || cb.Header().Get("Location") != "/orgs/equipo/seguridad/sso" || cookieOf(cb, auth.CookieName) != nil {
		t.Fatalf("vincular: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	expect(t, e.flashGet(t, cb, "/orgs/equipo/seguridad/sso", ana), 200, "Tu sesión ya cuenta como sesión de inicio de sesión único", "Exigirlo a todos los miembros")
	if e.count(t, `SELECT count(*) FROM sessions`) != sessions {
		t.Fatal("vincular no abre una sesión nueva")
	}
	if e.count(t, `SELECT count(*) FROM identities WHERE provider = $1`, auth.SSOProvider(e.conn(t).ID)) != 1 || e.audited(t, "sso.identity.linked") != 1 {
		t.Fatal("la identidad queda ligada y auditada")
	}
	if role, _ := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: mustUser(t, e.env, "ana").ID}); role != "owner" {
		t.Fatalf("vincular no cambia el rol: %q", role)
	}

	// Un lector con su sesión normal sigue entrando mientras la política esté apagada.
	beto := e.addUser(t, "beto", "reader", false)
	betoNormal := e.loginAs(t, "beto")
	expect(t, e.do(t, "GET", "/orgs/equipo/proyectos", nil, betoNormal), 200)

	// Ahora sí: Ana lo exige.
	w = e.do(t, "POST", "/orgs/equipo/seguridad/sso/exigir", url.Values{"exigir": {"si"}}, ana)
	expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Encendido", "Dejar de exigirlo")
	if !mustOrg(t, e.env).RequireSso || e.audited(t, "sso.required.enabled") != 1 {
		t.Fatal("la política queda encendida y auditada")
	}
	// Con la política encendida no se puede desactivar ni borrar la conexión (todos se quedarían fuera).
	w = e.do(t, "POST", "/orgs/equipo/seguridad/sso/desactivar", url.Values{}, ana)
	expect(t, w, 303)
	if e.conn(t).State != "active" {
		t.Fatal("con «exigir» encendido la conexión no se desactiva")
	}
	expect(t, e.do(t, "POST", "/orgs/equipo/seguridad/sso/borrar", url.Values{}, ana), 303)
	if _, err := e.q.GetSSOConnectionOfOrg(ctx, org.ID); err != nil {
		t.Fatal("con «exigir» encendido la conexión no se borra")
	}

	// Beto, con su sesión normal, ve el muro en todo lo de la organización y en sus proyectos; lo suyo personal sigue abierto.
	for _, p := range []string{"/orgs/equipo/proyectos", "/orgs/equipo/miembros", "/equipo/jig/"} {
		wall := e.do(t, "GET", p, nil, betoNormal)
		expect(t, wall, http.StatusForbidden, "Esta organización exige inicio de sesión único", "/sso/"+ssoRef+"/entrar")
		if cc := wall.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
			t.Errorf("%s: el muro no se guarda en caché: %q", p, cc)
		}
	}
	expect(t, e.do(t, "GET", "/ajustes/perfil", nil, betoNormal), 200)
	// Ana, con su sesión que ya es SSO, abre todo.
	expect(t, e.get(t, "/orgs/equipo/proyectos"), 200)
	// Un dueño sin sesión SSO sí puede abrir la pantalla de seguridad para apagar la política (única excepción).
	carla := e.addUser(t, "carla", "owner", false)
	carlaCookie := e.loginAs(t, carla.Handle)
	expect(t, e.do(t, "GET", "/orgs/equipo/proyectos", nil, carlaCookie), http.StatusForbidden, "cambiar la política")
	expect(t, e.do(t, "GET", "/orgs/equipo/seguridad/sso", nil, carlaCookie), 200, "Dejar de exigirlo")

	// Beto entra por SSO (vincula su cuenta con su sesión) y el muro se levanta para él.
	e.idp.Subject = "sub-beto"
	e.idp.Claims["email"] = "beto@empresa.test"
	cb = e.vincular(t, betoNormal)
	if cb.Code != 303 || cb.Header().Get("Location") != "/orgs/equipo/proyectos" {
		t.Fatalf("beto vincula: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	expect(t, e.do(t, "GET", "/orgs/equipo/proyectos", nil, betoNormal), 200)

	// La sesión SSO caduca según las horas de la conexión: pasadas, vuelve el muro.
	if _, err := e.pl.Exec(ctx, `UPDATE sessions SET sso_at = now() - interval '200 hours' WHERE user_id = $1`, beto.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.do(t, "GET", "/orgs/equipo/proyectos", nil, betoNormal), http.StatusForbidden, "Esta organización exige inicio de sesión único")

	// El muro promete volver: recuerda la página pedida (no lo que pide sola una página abierta) y la entrada lleva a ella.
	poll := httptest.NewRequest(http.MethodGet, origin+"/orgs/equipo/proyectos", nil)
	poll.Header.Set("HX-Request", "true")
	poll.AddCookie(betoNormal)
	pw := httptest.NewRecorder()
	e.h.ServeHTTP(pw, poll)
	if pw.Code != http.StatusForbidden || cookieOf(pw, "jighub_volver") != nil {
		t.Fatalf("una petición en segundo plano no cambia a dónde volver: %d", pw.Code)
	}
	back := cookieOf(e.do(t, "GET", "/equipo/jig/", nil, betoNormal), "jighub_volver")
	if back == nil {
		t.Fatal("el muro recuerda la página pedida")
	}
	cb = e.flow(t, "/sso/"+ssoRef+"/entrar", betoNormal, back)
	if cb.Code != 303 || cb.Header().Get("Location") != "/equipo/jig/" {
		t.Fatalf("tras el muro se vuelve a la página: %d %s", cb.Code, cb.Header().Get("Location"))
	}

	// Guardar una conexión activa dice que sigue activa, no que haya que activarla.
	keep := e.ssoForm()
	keep.Set("client_secret", "")
	w = e.do(t, "POST", "/orgs/equipo/seguridad/sso", keep, ana)
	expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Sigue activa y los cambios ya valen")

	// Ana lo apaga y todos vuelven a entrar con su sesión normal.
	w = e.do(t, "POST", "/orgs/equipo/seguridad/sso/exigir", url.Values{"exigir": {"no"}}, ana)
	expect(t, e.flashGet(t, w, "/orgs/equipo/seguridad/sso", ana), 200, "Ya no se exige")
	expect(t, e.do(t, "GET", "/orgs/equipo/proyectos", nil, betoNormal), 200)
	if e.audited(t, "sso.required.disabled") != 1 {
		t.Fatal("apagar la política se audita")
	}
}

// Un SSO no sustituye a la verificación en dos pasos de jighub, salvo que el proveedor dé fe con un `amr` que la conexión acepta.
func TestSSOYLaVerificacionEnDosPasos(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	// La instalación de una sola empresa: la conexión es de quien la administra y su SSO abre la cuenta entera.
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)

	// Primera entrada: alta de «nora» por SSO (sin TOTP todavía).
	e.idp.Subject = "sub-nora"
	e.idp.Claims["email"] = "nora@empresa.test"
	cb := e.flow(t, "/sso/"+ssoRef+"/entrar")
	ses := cookieOf(cb, auth.CookieName)
	if ses == nil {
		t.Fatalf("sin TOTP entra directo: %d", cb.Code)
	}
	// «nora» activa su verificación en dos pasos desde Ajustes.
	e.cookie = ses
	_, codes := e.activarTOTP(t)

	// 1. Con TOTP y un proveedor que no da fe de un segundo factor: pide el código y no hay sesión.
	cb = e.flow(t, "/sso/"+ssoRef+"/entrar")
	if cb.Code != 303 || cb.Header().Get("Location") != "/entrar/verificar" || cookieOf(cb, auth.CookieName) != nil {
		t.Fatalf("con TOTP: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	pending := cookieOf(cb, "jighub_2fa")
	if pending == nil {
		t.Fatal("falta la cookie del reto")
	}
	expect(t, e.do(t, "GET", "/entrar/verificar", nil, pending), 200, "Verificación en dos pasos", "@nora")
	// 2. Un código malo no abre sesión; uno bueno sí, y la sesión que sale del reto sigue siendo SSO.
	expect(t, e.do(t, "POST", "/entrar/verificar", url.Values{"codigo": {"000000"}}, pending), http.StatusUnauthorized, "Ese código no es correcto")
	ok := e.do(t, "POST", "/entrar/verificar", url.Values{"codigo": {codes[0]}}, pending)
	sso2 := cookieOf(ok, auth.CookieName)
	if ok.Code != 303 || sso2 == nil {
		t.Fatalf("con el código se entra: %d", ok.Code)
	}
	if e.count(t, `SELECT count(*) FROM sessions WHERE token_hash = $1 AND sso_connection_id = $2 AND sso_at IS NOT NULL`, auth.SessionHash(sso2.Value), e.conn(t).ID) != 1 ||
		e.count(t, `SELECT count(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.handle = 'nora' AND s.sso_connection_id IS NOT NULL`) != 2 {
		t.Fatal("la sesión que sale del reto sigue siendo SSO (y la primera también)")
	}

	// 3. Un amr del proveedor que la conexión no acepta no sustituye al código.
	e.idp.Claims["amr"] = []string{"pwd", "otp"}
	cb = e.flow(t, "/sso/"+ssoRef+"/entrar")
	if cb.Header().Get("Location") != "/entrar/verificar" || cookieOf(cb, auth.CookieName) != nil {
		t.Fatalf("amr no aceptado: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	// 4. Con un amr que la conexión acepta (mfa) el proveedor da fe y no se pide el código otra vez.
	e.idp.Claims["amr"] = []string{"pwd", "mfa"}
	cb = e.flow(t, "/sso/"+ssoRef+"/entrar")
	if cb.Code != 303 || cb.Header().Get("Location") != "/orgs/equipo/proyectos" || cookieOf(cb, auth.CookieName) == nil {
		t.Fatalf("amr aceptado: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	if e.count(t, `SELECT count(*) FROM audit_events WHERE action = 'sso.login' AND detail->>'segundo_factor' = 'proveedor'`) != 1 {
		t.Fatal("la auditoría dice que el proveedor dio fe del segundo factor")
	}
	if got := e.count(t, `SELECT count(*) FROM second_factor_challenges WHERE sso_connection_id IS NOT NULL`); got < 1 {
		t.Fatalf("los retos pendientes recuerdan la conexión: %d", got)
	}
}

// El límite de intentos protege la búsqueda por correo y la entrada.
func TestSSOLimiteDeIntentos(t *testing.T) {
	e := newSSOEnv(t)
	var last *httptest.ResponseRecorder
	for i := 0; i < 40; i++ {
		r := httptest.NewRequest(http.MethodPost, origin+"/sso/entrar", strings.NewReader(url.Values{"correo": {"x@y.test"}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		r.RemoteAddr = "203.0.113.50:4000"
		last = httptest.NewRecorder()
		e.h.ServeHTTP(last, r)
		if last.Code == http.StatusTooManyRequests {
			if last.Header().Get("Retry-After") == "" || !strings.Contains(last.Body.String(), "30 intentos de entrada desde tu conexión por minuto") {
				t.Fatalf("el aviso dice cuál, cuánto y cuándo: %v %s", last.Header(), last.Body.String())
			}
			return
		}
	}
	t.Fatalf("40 intentos seguidos desde la misma dirección deben toparse con el límite: %d", last.Code)
}

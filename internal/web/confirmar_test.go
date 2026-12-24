package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/store"
)

// «Confirma que eres tú» antes de un cambio sensible (docs/CUENTAS-Y-PERMISOS.md).

const pideConfirmar = "Confirma que eres tú"

// sesionSinConfirmar abre una sesión como la de quien entró hace rato: vale para todo menos para lo sensible.
func (e *env) sesionSinConfirmar(t *testing.T, handle string) *http.Cookie {
	t.Helper()
	tok, err := e.service.NewSession(context.Background(), mustUser(t, e, handle).ID, auth.Client{UserAgent: "prueba"})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: auth.CookieName, Value: tok}
}

func (e *env) cuenta(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pl.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) sql(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := e.pl.Exec(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestLoSensiblePideConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	e.addUser(t, "beto", "reader", false)
	beto := mustUser(t, e, "beto")
	_, codes := e.activarTOTP(t)
	recien := e.cookie
	e.cookie = e.sesionSinConfirmar(t, "ana")

	// Cada ruta sensible enseña la confirmación en vez de actuar. El id no importa: la puerta va antes que la búsqueda.
	id := uuid.NewString()
	rutas := []string{
		"/ajustes/tokens",
		"/ajustes/tokens/" + id + "/rotar",
		"/ajustes/agentes/robot/tokens",
		"/ajustes/agentes/robot/tokens/" + id + "/rotar",
		"/orgs/equipo/agentes/robot/tokens",
		"/orgs/equipo/agentes/robot/tokens/" + id + "/rotar",
		"/orgs/equipo/seguridad/scim/tokens",
		"/orgs/equipo/identidad-ci",
		"/orgs/equipo/identidad-ci/" + id + "/estado",
		"/equipo/jig/ajustes/ci",
		"/ajustes/desarrollador/aplicaciones",
		"/ajustes/desarrollador/aplicaciones/" + id + "/secreto",
		"/orgs/equipo/aplicaciones",
		"/orgs/equipo/aplicaciones/" + id + "/secreto",
		"/ajustes/seguridad/passkey/" + id + "/quitar",
		"/ajustes/seguridad/identidad/" + id + "/quitar",
		"/ajustes/seguridad/asegurar",
		"/ajustes/dos-pasos/iniciar",
		"/ajustes/dos-pasos/confirmar",
		"/ajustes/dos-pasos/codigos",
		"/ajustes/dos-pasos/desactivar",
		"/admin/cuentas/beto/administrador",
		"/admin/cuentas/beto/correo",
		"/orgs/equipo/miembros/" + beto.ID.String() + "/rol",
		"/orgs/equipo/seguridad/sso",
		"/orgs/equipo/seguridad/sso/activar",
		"/orgs/equipo/seguridad/sso/desactivar",
		"/orgs/equipo/seguridad/sso/borrar",
		"/orgs/equipo/seguridad/sso/exigir",
		"/orgs/equipo/seguridad/sso/clave/rotar",
		"/orgs/equipo/seguridad/sso/dominios",
		"/orgs/equipo/seguridad/sso/dominios/" + id + "/verificar",
		"/orgs/equipo/seguridad/sso/dominios/" + id + "/quitar",
		"/orgs/equipo/seguridad/sso/saml",
		"/orgs/equipo/seguridad/sso/saml/certificado/preparar",
		"/orgs/equipo/seguridad/sso/saml/certificado/activar",
		"/orgs/equipo/seguridad/sso/saml/certificado/descartar",
		"/orgs/equipo/seguridad/sso/grupos",
		"/orgs/equipo/seguridad/sso/grupos/atributo",
		"/orgs/equipo/seguridad/sso/grupos/" + id + "/quitar",
	}
	for _, p := range rutas {
		w := e.cpost(t, p, url.Values{"nombre": {"escrito a mano"}, "rol": {"owner"}, "cargo": {"dar"}, "correo": {"nueva@otra.test"}, "activa": {"si"}})
		if b := body(w); w.Code != 200 || !strings.Contains(b, pideConfirmar) || !strings.Contains(b, `value="escrito a mano"`) {
			t.Errorf("%s sin confirmar: %d %.200s", p, w.Code, b)
		}
		if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
			t.Errorf("%s: la confirmación no se guarda en caché: %q", p, cc)
		}
	}
	// La dirección de avisos: solo cuando cambia, y antes de guardar nada.
	w := e.cpost(t, "/ajustes/avisos", url.Values{"email": {"nueva@otra.test"}, "resumen": {"hora"}})
	expect(t, w, 200, pideConfirmar, `value="nueva@otra.test"`)
	if n := e.cuenta(t, `SELECT count(*) FROM notification_prefs WHERE digest = 'hora' OR email = 'nueva@otra.test'`); n != 0 {
		t.Fatal("sin confirmar no se guarda nada")
	}
	// Las peticiones JSON (passkeys) reciben 403 con la dirección a la que ir.
	j := e.post(t, "/ajustes/seguridad/passkey/inicio", nil, map[string]string{"json": "{}", "Origin": origin})
	expect(t, j, http.StatusForbidden, "/ajustes/confirmar?volver=")

	if n := e.cuenta(t, `SELECT count(*) FROM api_tokens`) + e.cuenta(t, `SELECT count(*) FROM user_totp WHERE confirmed_at IS NULL`); n != 0 {
		t.Fatalf("algo se creó sin confirmar: %d", n)
	}
	if u := mustUser(t, e, "beto"); u.IsInstanceAdmin {
		t.Fatal("beto no puede haber quedado de administrador")
	}

	// Un código malo no confirma y queda auditado.
	pendiente := url.Values{"volver": {"/ajustes/tokens"}, "accion": {"/ajustes/tokens"}, "c.nombre": {"CLI"}, "c.dias": {"30"}, "c.permiso": {"project.read", "user.read"}, "c.alcance": {"todos"}}
	pendiente.Set("codigo", "000000")
	expect(t, e.cpost(t, "/ajustes/confirmar", pendiente), http.StatusUnauthorized, "no es correcto", `value="CLI"`)
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'auth.confirm.failed'`); n != 1 {
		t.Fatalf("fallo auditado: %d", n)
	}
	// Con un código bueno se ofrece enviar lo pendiente: lo manda la persona, no jighub.
	pendiente.Set("codigo", codes[0])
	listo := e.cpost(t, "/ajustes/confirmar", pendiente)
	ok := expect(t, listo, 200, "Confirmado", `action="/ajustes/tokens"`, `name="nombre" value="CLI"`, "Continuar")
	// La sesión cambia de token: la cookie de antes (o una copia) deja de valer.
	antes, nueva := e.cookie, cookieOf(listo, auth.CookieName)
	if nueva == nil || nueva.Value == antes.Value {
		t.Fatal("confirmar no entregó una cookie nueva")
	}
	if got := e.get(t, "/ajustes/tokens"); got.Code != http.StatusSeeOther {
		t.Fatalf("el token anterior sigue valiendo: %d", got.Code)
	}
	e.cookie = nueva
	if strings.Contains(ok, codes[0]) {
		t.Error("el código no se repite en la página")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM api_tokens`); n != 0 {
		t.Fatal("confirmar no envía nada por su cuenta")
	}
	form := url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"project.read", "user.read"}, "alcance": {"todos"}}
	expect(t, e.cpost(t, "/ajustes/tokens", form), 200, "Token «CLI»")
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'auth.confirm'`); n != 1 {
		t.Fatalf("confirmación auditada: %d", n)
	}

	// La confirmación es de esa sesión y vence a las 2 horas.
	confirmada := e.cookie
	e.cookie = e.sesionSinConfirmar(t, "ana")
	expect(t, e.cpost(t, "/ajustes/tokens", form), 200, pideConfirmar)
	e.sql(t, `UPDATE sessions SET confirmed_at = $1`, time.Now().Add(-auth.ConfirmTTL-time.Second))
	for _, c := range []*http.Cookie{confirmada, recien} {
		e.cookie = c
		expect(t, e.cpost(t, "/ajustes/tokens", form), 200, pideConfirmar)
	}
}

// Con una passkey en la cuenta, el código de dos pasos ya no basta: es más débil.
func TestConPasskeyNoSeConfirmaConElCodigo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	_, codes := e.activarTOTP(t)
	ana := mustUser(t, e, "ana")
	if err := e.q.AddCredential(context.Background(), store.AddCredentialParams{CredentialID: []byte("llave"), UserID: ana.ID, Name: "llave", Credential: []byte(`{"ID":"bGxhdmU="}`)}); err != nil {
		t.Fatal(err)
	}
	// La sesión confirmada antes con el enlace de recuperación sigue valiendo; una confirmada solo con código, no.
	e.cookie = e.sesionSinConfirmar(t, "ana")
	e.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'totp'`)
	expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}}), 200, pideConfirmar, "Confirmar con passkey")

	page := expect(t, e.get(t, "/ajustes/confirmar?volver=/ajustes/tokens"), 200, "Confirmar con passkey", `data-passkey="confirmar"`, "jighub admin enlace ana")
	if strings.Contains(page, `name="codigo"`) {
		t.Error("con passkey no se ofrece el código")
	}
	w := e.cpost(t, "/ajustes/confirmar", url.Values{"codigo": {codes[0]}, "volver": {"/ajustes/tokens"}})
	expect(t, w, http.StatusForbidden, "más fuerte")
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'auth.confirm.failed'`); n != 1 {
		t.Fatalf("intento auditado: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM recovery_codes WHERE used_at IS NOT NULL`); n != 0 {
		t.Fatal("el intento rechazado no gasta códigos de recuperación")
	}
	// Las opciones que se piden al navegador exigen verificación de usuario.
	opts := e.post(t, "/ajustes/confirmar/passkey/inicio", nil, map[string]string{"json": "{}", "Origin": origin})
	expect(t, opts, 200, `"userVerification":"required"`)
}

// La salida de quien perdió la passkey: un enlace emitido en el servidor, también para quien no es el dueño.
func TestElEnlaceDeRecuperacionCuentaComoConfirmacion(t *testing.T) {
	e := newEnv(t)
	beto := e.addUser(t, "beto", "reader", false)
	if err := e.q.AddCredential(context.Background(), store.AddCredentialParams{CredentialID: []byte("perdida"), UserID: beto.ID, Name: "perdida", Credential: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	link, err := e.service.RecoveryLinkFor(context.Background(), origin, "@beto")
	if err != nil {
		t.Fatal(err)
	}
	e.cookie = cookieOf(e.useLink(t, link), auth.CookieName)
	if e.cookie == nil {
		t.Fatal("el enlace no abrió sesión")
	}
	expect(t, e.cpost(t, "/ajustes/seguridad/passkey/cGVyZGlkYQ/quitar", nil), http.StatusSeeOther)
	if _, err := e.service.RecoveryLinkFor(context.Background(), origin, "nadie"); err == nil {
		t.Fatal("no hay enlace para quien no existe")
	}
}

// Una cuenta sin ningún factor no cambia nada sensible desde una sesión de hace rato: entra otra vez y añade el primero.
func TestSinFactoresHayQueVolverAEntrar(t *testing.T) {
	e := newEnv(t)
	e.addUser(t, "nuevo", "reader", false)
	e.cookie = e.sesionSinConfirmar(t, "nuevo")
	form := url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"project.read"}, "alcance": {"todos"}}
	expect(t, e.cpost(t, "/ajustes/tokens", form), 200, pideConfirmar)
	expect(t, e.cpost(t, "/ajustes/dos-pasos/iniciar", nil), 200, pideConfirmar)
	expect(t, e.get(t, "/ajustes/confirmar?volver=/ajustes/tokens"), 200, "Entra otra vez", "jighub admin enlace nuevo")
	if n := e.cuenta(t, `SELECT (SELECT count(*) FROM api_tokens) + (SELECT count(*) FROM user_totp)`); n != 0 {
		t.Fatalf("sin confirmar se creó algo: %d", n)
	}

	// Con el enlace entra recién confirmada: activa los dos pasos (también sin passkeys) y sigue.
	link, err := e.service.RecoveryLinkFor(context.Background(), origin, "@nuevo")
	if err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	e.cookie = cookieOf(e.useLink(t, link), auth.CookieName)
	if e.cookie == nil {
		t.Fatal("el enlace no abrió sesión")
	}
	e.activarTOTP(t)
	expect(t, e.cpost(t, "/ajustes/tokens", form), 200, "Token «CLI»")
	// Confirmada, la pantalla no tiene nada que pedir: devuelve a donde se iba, y nunca fuera de jighub.
	for volver, want := range map[string]string{"/ajustes/tokens": "/ajustes/tokens", "//malo.test": "/ajustes/seguridad", "https://malo.test/": "/ajustes/seguridad"} {
		w := e.get(t, "/ajustes/confirmar?volver="+url.QueryEscape(volver))
		if w.Code != 303 || w.Header().Get("Location") != want {
			t.Errorf("volver %q: %d %q", volver, w.Code, w.Header().Get("Location"))
		}
	}
}

// Un token no tiene sesión: no crea tokens ni cambia factores.
func TestUnTokenNoCreaTokensNiCambiaFactores(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	form := url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"project.read", "user.read"}, "alcance": {"todos"}}
	tok := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", form), 200, "Token «CLI»"))
	e.cookie = nil
	for _, p := range []string{"/ajustes/tokens", "/ajustes/dos-pasos/iniciar", "/ajustes/seguridad/passkey/inicio", "/ajustes/confirmar", "/admin/cuentas/ana/correo"} {
		w := e.post(t, p, form, map[string]string{"Authorization": "Bearer " + tok, "Origin": origin})
		if w.Code != 303 || w.Header().Get("Location") != "/entrar" {
			t.Errorf("%s con un token: %d %q", p, w.Code, w.Header().Get("Location"))
		}
	}
	if n := e.cuenta(t, `SELECT count(*) FROM api_tokens`); n != 1 {
		t.Fatalf("tokens: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM user_totp`); n != 0 {
		t.Fatal("un token no empieza el alta de dos pasos")
	}
}

// El cargo de dueño (la forma de traspasar una organización) pide confirmar; el resto de roles, no.
func TestCambiarDeDuenoPideConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.activarTOTP(t)
	beto := e.addUser(t, "beto", "reader", false)
	e.cookie = e.sesionSinConfirmar(t, "ana")
	base := "/orgs/equipo/miembros/" + beto.ID.String()
	expect(t, e.cpost(t, base+"/rol", url.Values{"rol": {"contributor"}}), http.StatusSeeOther)
	expect(t, e.cpost(t, base+"/rol", url.Values{"rol": {"owner"}}), 200, pideConfirmar)
	expect(t, e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"beto"}, "rol": {"owner"}}), 200, pideConfirmar)
	ana := mustUser(t, e, "ana")
	expect(t, e.cpost(t, "/orgs/equipo/miembros/"+ana.ID.String()+"/quitar", nil), 200, pideConfirmar)
	if n := e.cuenta(t, `SELECT count(*) FROM org_members WHERE role = 'owner'`); n != 1 {
		t.Fatalf("dueños: %d", n)
	}
}

// Sin correo saliente la dirección no se puede confirmar: la pantalla lo explica y el administrador de la instalación la
// cambia, con aviso a la anterior y a la nueva.
func TestElAdministradorCambiaLaDireccionDeAvisos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	beto := e.addUser(t, "beto", "reader", false)
	e.sql(t, `INSERT INTO notification_prefs (user_id, email) VALUES ($1, 'vieja@otra.test')`, beto.ID)

	expect(t, e.get(t, "/ajustes/avisos"), 200, "no se puede confirmar una dirección nueva", "/admin/cuentas")
	expect(t, e.get(t, "/admin/cuentas"), 200, "Cambiar dirección de avisos", `action="/admin/cuentas/beto/correo"`)

	w := e.cpost(t, "/admin/cuentas/beto/correo", url.Values{"correo": {"nueva@otra.test"}})
	expect(t, w, http.StatusSeeOther)
	expect(t, e.getAfter(t, "/admin/cuentas", w), 200, "Dirección de avisos de @beto cambiada")
	if n := e.cuenta(t, `SELECT count(*) FROM notification_prefs WHERE user_id = $1 AND email = 'nueva@otra.test'`, beto.ID); n != 1 {
		t.Fatal("rige enseguida")
	}
	for _, a := range []string{"vieja@otra.test", "nueva@otra.test"} {
		if n := e.cuenta(t, `SELECT count(*) FROM security_mails WHERE user_id = $1 AND address = $2`, beto.ID, a); n != 1 {
			t.Errorf("aviso a %s: %d", a, n)
		}
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'account.email.changed' AND resource_id = 'beto' AND detail->>'origen' = 'administrador' AND detail->>'por' = 'ana'`); n != 1 {
		t.Fatalf("auditado: %d", n)
	}
	// Una dirección que no lo es se rechaza, y quien no administra la instalación ni ve la ruta.
	bad := e.cpost(t, "/admin/cuentas/beto/correo", url.Values{"correo": {"no es un correo"}})
	expect(t, e.getAfter(t, "/admin/cuentas", bad), 200, "Ese correo no parece válido")
	e.cookie = e.loginAs(t, "beto")
	expect(t, e.cpost(t, "/admin/cuentas/ana/correo", url.Values{"correo": {"x@otra.test"}}), http.StatusNotFound)
	page := expect(t, e.get(t, "/ajustes/avisos"), 200, "Quien administra la instalación puede cambiarla por ti")
	if strings.Contains(page, "JIGHUB_") {
		t.Error("los avisos enseñan variables de entorno a quien no administra")
	}
	if strings.Contains(page, `href="/admin/cuentas"`) {
		t.Error("quien no administra no ve el enlace")
	}
}

// crossSiteGet es la navegación a una ruta de jighub iniciada desde otra web.
func crossSiteGet(e *ssoEnv, path string, ses *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.AddCookie(ses)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// Una cuenta que solo entra por SSO confirma volviendo a identificarse allí: tiene que ser la misma y hacerlo ahora.
func TestConfirmarVolviendoAEntrarPorSSO(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	// La instalación de una sola empresa: la conexión es de quien la administra y su SSO abre la cuenta entera.
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	e.idp.Subject = "sub-nuevo"
	e.idp.Claims["email"] = "nuevo@empresa.test"
	cb := e.flow(t, "/sso/"+ssoRef+"/entrar")
	ses := cookieOf(cb, auth.CookieName)
	if ses == nil {
		t.Fatalf("la entrada no abrió sesión: %d", cb.Code)
	}
	form := url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"project.read"}, "alcance": {"todos"}}
	// Recién entrada, la sesión está confirmada.
	expect(t, e.do(t, "POST", "/ajustes/tokens", form, ses), 200, "Token «CLI»")
	e.sql(t, `UPDATE sessions SET confirmed_at = NULL, confirmed_method = ''`)
	expect(t, e.do(t, "POST", "/ajustes/tokens", form, ses), 200, pideConfirmar, "Entrar de nuevo con el inicio de sesión único", "rellenar el formulario otra vez")

	var identity uuid.UUID
	if err := e.pl.QueryRow(context.Background(), `SELECT id FROM identities WHERE subject = 'sub-nuevo'`).Scan(&identity); err != nil {
		t.Fatal(err)
	}
	start := "/ajustes/confirmar/proveedor/" + identity.String() + "?volver=/ajustes/tokens"
	w := e.do(t, "GET", start, nil, ses)
	au, _ := url.Parse(w.Header().Get("Location"))
	if q := au.Query(); q.Get("prompt") != "login" || q.Get("max_age") != "0" {
		t.Fatalf("se pide identificarse de nuevo: %s", au)
	}
	confirmadas := func() int { return e.cuenta(t, `SELECT count(*) FROM sessions WHERE confirmed_method = 'proveedor'`) }
	rechazada := func(why string) {
		t.Helper()
		cb := e.flow(t, start, ses)
		if cb.Code != 303 || !strings.HasPrefix(cb.Header().Get("Location"), "/ajustes/confirmar") || confirmadas() != 0 {
			t.Fatalf("%s: %d %s", why, cb.Code, cb.Header().Get("Location"))
		}
	}
	rechazada("sin auth_time")
	e.idp.Claims["auth_time"] = time.Now().Add(-time.Hour).Unix()
	rechazada("autenticada hace una hora")
	e.idp.Claims["auth_time"] = time.Now().Unix()
	e.idp.Subject = "sub-otra-persona"
	rechazada("otra cuenta del proveedor")
	if n := e.cuenta(t, `SELECT count(*) FROM identities`); n != 1 {
		t.Fatal("confirmar no liga identidades")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'auth.confirm.failed'`); n != 3 {
		t.Fatalf("fallos auditados: %d", n)
	}

	// Un enlace puesto en otra web no confirma la sesión de nadie.
	r := crossSiteGet(e, start, ses)
	if r.Code != 303 || !strings.HasPrefix(r.Header().Get("Location"), "/ajustes/confirmar") {
		t.Fatalf("desde otro sitio no se empieza: %d %s", r.Code, r.Header().Get("Location"))
	}

	e.idp.Subject = "sub-nuevo"
	e.idp.Claims["auth_time"] = time.Now().Unix()
	sesiones := e.cuenta(t, `SELECT count(*) FROM sessions`)
	cb = e.flow(t, start, ses)
	nueva := cookieOf(cb, auth.CookieName)
	if cb.Code != 303 || cb.Header().Get("Location") != "/ajustes/tokens" || nueva == nil || nueva.Value == ses.Value {
		t.Fatalf("confirmar: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	if confirmadas() != 1 || e.cuenta(t, `SELECT count(*) FROM sessions`) != sesiones {
		t.Fatal("confirma la sesión que ya había, sin abrir otra")
	}
	expect(t, e.do(t, "POST", "/ajustes/tokens", form, nueva), 200, "Token «CLI»")
	if w := e.do(t, "GET", "/ajustes/tokens", nil, ses); w.Code != http.StatusSeeOther {
		t.Fatalf("el token anterior sigue valiendo: %d", w.Code)
	}
}

// Un secreto escrito a mano no vuelve en la página de confirmación: se escribe otra vez al enviar.
func TestElSecretoNoVuelveEnLaConfirmacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	_, codes := e.activarTOTP(t)
	e.cookie = e.sesionSinConfirmar(t, "ana")
	const sso, secreto = "/orgs/equipo/seguridad/sso", "secreto-escrito-a-mano"
	b := expect(t, e.cpost(t, sso, url.Values{"nombre": {"Okta"}, "client_secret": {secreto}}), 200, pideConfirmar, `name="s.client_secret" value="1"`)
	if strings.Contains(b, secreto) {
		t.Fatal("el secreto volvió en la pantalla de confirmación")
	}
	pending := url.Values{"volver": {sso}, "accion": {sso}, "c.nombre": {"Okta"}, "s.client_secret": {"1"}, "codigo": {codes[0]}}
	expect(t, e.cpost(t, "/ajustes/confirmar", pending), 200, "Confirmado", `name="nombre" value="Okta"`, `name="client_secret" type="password"`)
}

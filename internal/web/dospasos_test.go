package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/store"
	"jighub/internal/totp"
)

var (
	claveRe    = regexp.MustCompile(`translate="no">([A-Z2-7 ]+)</code>`)
	recuperaRe = regexp.MustCompile(`[a-z2-9]{4}(?:-[a-z2-9]{4}){3}`)
)

// activarTOTP da de alta el segundo factor por la web con la sesión actual y devuelve el secreto y los códigos de recuperación.
func (e *env) activarTOTP(t *testing.T) ([]byte, []string) {
	t.Helper()
	expect(t, e.cpost(t, "/ajustes/dos-pasos/iniciar", nil), http.StatusSeeOther)
	page := expect(t, e.get(t, "/ajustes/dos-pasos"), 200, "Configura tu app", "Abrir en mi app de autenticación", "otpauth://totp/", "class=\"dp-qr\"", "<path d=\"M")
	m := claveRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no apareció la clave de configuración: %.600s", page)
	}
	secret, err := totp.DecodeSecret(m[1])
	if err != nil {
		t.Fatal(err)
	}
	w := e.cpost(t, "/ajustes/dos-pasos/confirmar", url.Values{"codigo": {totp.Code(secret, totp.Step(time.Now()))}})
	b := expect(t, w, 200, "Tus códigos de recuperación", "No se vuelven a mostrar")
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("la página con los códigos no se guarda: Cache-Control=%q", cc)
	}
	codes := recuperaRe.FindAllString(b, -1)
	if len(codes) != 10 {
		t.Fatalf("%d códigos de recuperación en la página", len(codes))
	}
	return secret, codes
}

func TestDosPasosDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.get(t, "/ajustes/dos-pasos"), 200, "Verificación en dos pasos", "Desactivada", "Activar verificación en dos pasos")
	// La pestaña está en los ajustes.
	expect(t, e.get(t, "/ajustes/seguridad"), 200, "Dos pasos")

	// Un código malo no activa nada y avisa.
	expect(t, e.cpost(t, "/ajustes/dos-pasos/iniciar", nil), http.StatusSeeOther)
	bad := e.cpost(t, "/ajustes/dos-pasos/confirmar", url.Values{"codigo": {"000000"}})
	expect(t, bad, http.StatusSeeOther)
	expect(t, e.getAfter(t, "/ajustes/dos-pasos", bad), 200, "Ese código no es correcto", "Configura tu app")
	expect(t, e.cpost(t, "/ajustes/dos-pasos/cancelar", nil), http.StatusSeeOther)
	expect(t, e.get(t, "/ajustes/dos-pasos"), 200, "Desactivada")

	_, codes := e.activarTOTP(t)
	page := expect(t, e.get(t, "/ajustes/dos-pasos"), 200, "Activada", "10 códigos de recuperación sin usar", "Desactivar")
	for _, c := range codes {
		if strings.Contains(page, c) {
			t.Fatal("los códigos de recuperación no se vuelven a mostrar")
		}
	}

	// Regenerar muestra los nuevos una vez. No pide el código otra vez: la sesión está confirmada (confirmar_test.go).
	b := expect(t, e.cpost(t, "/ajustes/dos-pasos/codigos", nil), 200, "Códigos de recuperación nuevos")
	if fresh := recuperaRe.FindAllString(b, -1); len(fresh) != 10 || fresh[0] == codes[0] {
		t.Fatalf("códigos nuevos: %v", fresh)
	}

	expect(t, e.cpost(t, "/ajustes/dos-pasos/desactivar", nil), http.StatusSeeOther)
	expect(t, e.get(t, "/ajustes/dos-pasos"), 200, "Desactivada")
	// Todo queda en la auditoría de la cuenta.
	ana := mustUser(t, e, "ana")
	rows, _ := e.q.ListAuditForActor(context.Background(), store.ListAuditForActorParams{ActorID: &ana.ID, ID: 1 << 62, Limit: 50})
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.Action] = true
	}
	for _, a := range []string{"auth.totp.enabled", "auth.totp.disabled", "auth.totp.failed", "auth.recovery_codes.regenerated"} {
		if !seen[a] {
			t.Errorf("falta %s en la auditoría: %v", a, seen)
		}
	}
}

func TestEntradaConSegundoFactor(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	secret, codes := e.activarTOTP(t)

	// Un enlace de recuperación a una cuenta con TOTP no abre sesión: lleva a la pantalla de verificación.
	e.cookie = nil
	link, err := e.service.RecoveryLink(context.Background(), "http://localhost:8080")
	if err != nil {
		t.Fatal(err)
	}
	w := e.useLink(t, link)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar/verificar" {
		t.Fatalf("la recuperación pide el segundo factor: %d %s", w.Code, w.Header().Get("Location"))
	}
	var challenge *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName {
			t.Fatal("no debe abrirse sesión antes del segundo factor")
		}
		if c.Name == "jighub_2fa" {
			challenge = c
		}
	}
	if challenge == nil {
		t.Fatal("falta la cookie del reto")
	}
	// Con solo el reto no se entra a nada.
	e.cookie = challenge
	if w := e.get(t, "/proyectos"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" {
		t.Fatalf("el reto no es una sesión: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := e.get(t, "/ajustes/dos-pasos"); w.Code != http.StatusSeeOther {
		t.Fatalf("ni los ajustes: %d", w.Code)
	}
	expect(t, e.get(t, "/entrar/verificar"), 200, "Verificación en dos pasos", "@ana", "con un enlace de recuperación", "Verificar y entrar")

	// Código malo: no entra y se queda en la pantalla. Código bueno: abre sesión y gasta el reto.
	expect(t, e.cpost(t, "/entrar/verificar", url.Values{"codigo": {"000000"}}), http.StatusUnauthorized, "Ese código no es correcto")
	good := totp.Code(secret, totp.Step(time.Now())+1) // el paso del alta ya se gastó
	w = e.cpost(t, "/entrar/verificar", url.Values{"codigo": {good}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/proyectos" {
		t.Fatalf("código bueno: %d %s", w.Code, w.Header().Get("Location"))
	}
	var session *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			session = c
		}
	}
	if session == nil {
		t.Fatal("el segundo factor abre la sesión")
	}
	e.cookie = session
	expect(t, e.get(t, "/proyectos"), 200)
	// El reto ya se gastó.
	e.cookie = challenge
	if w := e.get(t, "/entrar/verificar"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" {
		t.Fatalf("el reto se gasta: %d %s", w.Code, w.Header().Get("Location"))
	}

	// Un código de recuperación también sirve, una vez.
	e.cookie = nil
	link, _ = e.service.RecoveryLink(context.Background(), "http://localhost:8080")
	w = e.useLink(t, link)
	challenge = nil
	for _, c := range w.Result().Cookies() {
		if c.Name == "jighub_2fa" {
			challenge = c
		}
	}
	e.cookie = challenge
	if w := e.cpost(t, "/entrar/verificar", url.Values{"codigo": {codes[0]}}); w.Code != http.StatusSeeOther {
		t.Fatalf("código de recuperación: %d", w.Code)
	}
	e.cookie = nil
	link, _ = e.service.RecoveryLink(context.Background(), "http://localhost:8080")
	w = e.useLink(t, link)
	for _, c := range w.Result().Cookies() {
		if c.Name == "jighub_2fa" {
			e.cookie = c
		}
	}
	expect(t, e.cpost(t, "/entrar/verificar", url.Values{"codigo": {codes[0]}}), http.StatusUnauthorized)

	// Cinco fallos bloquean el código de la app unos minutos; los de recuperación siguen sirviendo.
	var last *httptest.ResponseRecorder
	for i := 0; i < 5; i++ {
		last = e.cpost(t, "/entrar/verificar", url.Values{"codigo": {"000000"}})
	}
	expect(t, last, http.StatusTooManyRequests, "Demasiados códigos de la app incorrectos")
	// Desde otra dirección: la primera ya gastó los 10 códigos por IP (el del alta y estos nueve).
	r := httptest.NewRequest(http.MethodPost, origin+"/entrar/verificar", strings.NewReader(url.Values{"codigo": {codes[1]}}.Encode()))
	r.RemoteAddr = "198.51.100.7:4000"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	r.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/proyectos" {
		t.Fatalf("con la app bloqueada, el código de recuperación entra: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestPoliticaDeOrganizacionDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana, dueña de «equipo», sin ningún factor
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")

	// Encenderla sin cumplirla uno mismo no se puede.
	expect(t, e.get(t, "/orgs/equipo/seguridad"), 200, "Exigir verificación en dos pasos o passkey", "Quién cumple")
	expect(t, e.cpost(t, "/orgs/equipo/seguridad", url.Values{"exigir": {"si"}}), http.StatusSeeOther)
	expect(t, e.get(t, "/orgs/equipo/seguridad"), 200, "cumplirla tú primero")
	if o, _ := e.q.GetOrgBySlug(ctx, "equipo"); o.RequireStrongAuth {
		t.Fatal("no debió encenderse")
	}
	e.activarTOTP(t)
	expect(t, e.cpost(t, "/orgs/equipo/seguridad", url.Values{"exigir": {"si"}}), http.StatusSeeOther)
	if o, _ := e.q.GetOrgBySlug(ctx, "equipo"); !o.RequireStrongAuth {
		t.Fatal("debió encenderse")
	}
	expect(t, e.get(t, "/equipo/jig/ajustes"), 200)
	anaCookie := e.cookie

	// Beto es de la organización y no tiene factor: ve la pantalla que lo explica en proyectos y en la organización.
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID)
	betoCookie := e.cookie
	for _, p := range []string{"/equipo/jig/ajustes", "/equipo/jig/tronco", "/orgs/equipo/proyectos", "/orgs/equipo/miembros"} {
		expect(t, e.get(t, p), http.StatusForbidden, "Esta organización exige verificación en dos pasos", "Activar verificación en dos pasos", "Registrar una passkey")
	}
	// Al entrar (/proyectos) y en «Para mirar» se le dice por qué no le llega nada, sin nombrar proyectos.
	for _, p := range []string{"/proyectos", "/para-mirar"} {
		b := expect(t, e.get(t, p), 200, "no recibes avisos ni correos de sus proyectos", `href="/ajustes/dos-pasos"`)
		if strings.Contains(b, `href="/equipo/jig`) {
			t.Fatalf("%s enseña un proyecto a quien no cumple", p)
		}
	}
	// Lo demás de su cuenta sigue funcionando, para que pueda activar el factor.
	expect(t, e.get(t, "/ajustes/dos-pasos"), 200, "Activar verificación en dos pasos")

	// La API con un token suyo también lo respeta: el token no es un segundo factor.
	b := expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"project.read", "org.read", "user.read"}, "alcance": {"todos"}}), 200, "Token «CLI»")
	tok := tokenRe.FindString(b)
	if code, _ := e.api(t, "/api/v1/projects/equipo/jig", tok); code == 200 {
		t.Fatal("la API no debe abrir el proyecto a un token de quien no cumple")
	}
	if code, obj := e.api(t, "/api/v1/user", tok); code != 200 || obj["handle"] != "beto" {
		t.Fatalf("su perfil sí: %d %v", code, obj)
	}

	// Una passkey cumple: con ella Beto entra.
	if err := e.q.AddCredential(ctx, store.AddCredentialParams{CredentialID: []byte("llave-beto"), UserID: beto.ID, Name: "llave", Credential: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/ajustes"), 200)
	if b := expect(t, e.get(t, "/para-mirar"), 200); strings.Contains(b, "no recibes avisos ni correos") {
		t.Fatal("con un factor ya no se avisa")
	}
	if code, _ := e.api(t, "/api/v1/projects/equipo/jig", tok); code != 200 {
		t.Fatalf("con una passkey, el mismo token abre el proyecto: %d", code)
	}

	// Los dueños ven quién cumple.
	e.cookie = anaCookie
	page := expect(t, e.get(t, "/orgs/equipo/seguridad"), 200, "Encendida", "@ana", "@beto", "Passkey", "Dos pasos")
	if strings.Contains(page, "Falta") {
		t.Fatalf("todos cumplen: %.800s", page)
	}
	// Beto pierde su passkey: aparece como faltante, sin expulsarlo de la lista, y puede apagar la política (es dueño).
	if _, err := e.pool(t).Exec(ctx, `DELETE FROM webauthn_credentials WHERE user_id = $1`, beto.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/orgs/equipo/seguridad"), 200, "1 persona está sin passkey", "Falta")
	e.cookie = betoCookie
	expect(t, e.get(t, "/equipo/jig/ajustes"), http.StatusForbidden, "cambiar la política")
	expect(t, e.get(t, "/orgs/equipo/seguridad"), 200)
	expect(t, e.cpost(t, "/orgs/equipo/seguridad", url.Values{"exigir": {"no"}}), http.StatusSeeOther)
	expect(t, e.get(t, "/equipo/jig/ajustes"), 200)
	// Quien no es dueño no ve la pestaña.
	reader, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "lola", DisplayName: "Lola"})
	_ = e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: reader.ID, Role: "reader"})
	e.sessionFor(t, reader.ID)
	expect(t, e.get(t, "/orgs/equipo/seguridad"), http.StatusNotFound)
}

// getAfter hace un GET llevando el aviso de una sola vez (cookie jighub_aviso) que dejó la respuesta anterior.
func (e *env) getAfter(t *testing.T, path string, prev *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	for _, c := range prev.Result().Cookies() {
		if c.Name == "jighub_aviso" {
			r.AddCookie(c)
		}
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

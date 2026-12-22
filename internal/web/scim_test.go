package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/secret"
	"jighub/internal/sso"
	"jighub/internal/store"
)

var scimTokenRe = regexp.MustCompile(`jh_scim_[0-9A-Za-z]{40}`)

const scimPatchOp = "urn:ietf:params:scim:api:messages:2.0:PatchOp"

// scimNewToken crea un token SCIM por la pantalla, con la sesión de la dueña.
func scimNewToken(t *testing.T, e *env, org, name string) string {
	t.Helper()
	w := e.cpost(t, "/orgs/"+org+"/seguridad/scim/tokens", url.Values{"nombre": {name}, "dias": {"30"}, "rol": {"contributor"}})
	b := expect(t, w, 200, "Token «"+name+"»", "no se vuelve a mostrar")
	tok := scimTokenRe.FindString(b)
	if tok == "" {
		t.Fatalf("no apareció el token SCIM en la página: %.400s", b)
	}
	return tok
}

// scimVerificarDominio deja el dominio verificado en la organización: sin eso SCIM no da de alta ni enlaza sus correos.
func scimVerificarDominio(t *testing.T, e *env, org, domain string) {
	t.Helper()
	ctx := context.Background()
	o, err := e.q.GetOrgBySlug(ctx, org)
	if err != nil {
		t.Fatal(err)
	}
	row, err := e.q.CreateOrgDomain(ctx, store.CreateOrgDomainParams{OrgID: o.ID, Domain: domain, Token: sso.NewToken()})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := e.q.VerifyOrgDomain(ctx, row.ID); err != nil || n != 1 {
		t.Fatalf("verificar %s: %d %v", domain, n, err)
	}
}

// registroPorInvitacion es JIGHUB_SIGNUP=invite, lo de fábrica (newEnv lo deja cerrado): sin él, el directorio de una
// organización que no administra la instalación no crea cuentas.
func registroPorInvitacion(c *config.Config) { c.Signup = auth.SignupInvite }

// scimDo hace una petición al servidor SCIM sin sesión ni cabecera Origin: solo con el token.
func scimDo(t *testing.T, e *env, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://localhost:8080"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/scim+json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func scimJSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("la respuesta SCIM no es JSON (%d): %.300s", w.Code, w.Body.String())
	}
	return out
}

// scimRawToken inserta un token de una organización directamente (para probar vencido, revocado y de otra organización).
func scimRawToken(t *testing.T, e *env, org string, ago, ttl time.Duration, revoked bool) string {
	t.Helper()
	ctx := context.Background()
	o, err := e.q.GetOrgBySlug(ctx, org)
	if err != nil {
		t.Fatal(err)
	}
	raw := secret.New("jh_scim_", 40)
	now := time.Now()
	var revokedAt *time.Time
	if revoked {
		revokedAt = &now
	}
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO scim_tokens (org_id, name, token_hash, default_role, created_at, expires_at, revoked_at)
		VALUES ($1, 'directo', $2, 'reader', $3, $4, $5)`, o.ID, secret.Hash(raw), now.Add(-ago), now.Add(-ago).Add(ttl), revokedAt); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestScimPantallaYTokens(t *testing.T) {
	e := newEnv(t)
	e.login(t)

	expect(t, e.get(t, "/orgs/equipo/seguridad"), 200, "Configurar SCIM")
	b := expect(t, e.get(t, "/orgs/equipo/seguridad/scim"), 200, "Aprovisionamiento SCIM", "Conectar el proveedor",
		"http://localhost:8080/scim/v2/equipo", "Todavía no hay ninguno", "Crear token SCIM")
	if scimTokenRe.MatchString(b) {
		t.Fatal("la pantalla vacía no muestra ningún secreto")
	}

	w := e.cpost(t, "/orgs/equipo/seguridad/scim/tokens", url.Values{"nombre": {"Okta"}, "dias": {"30"}, "rol": {"maintainer"}})
	b = expect(t, w, 200, "Token «Okta»", "no se vuelve a mostrar")
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("la página con el secreto no se guarda: Cache-Control=%q", cc)
	}
	tok := scimTokenRe.FindString(b)
	if tok == "" {
		t.Fatalf("no apareció el token SCIM: %.400s", b)
	}
	// La segunda visita ya no lo repite; la lista dice cuándo vence y con qué rol suma gente.
	list := expect(t, e.get(t, "/orgs/equipo/seguridad/scim"), 200, "Okta", "Vence", "Sin usar", "Revocar el token Okta")
	if strings.Contains(list, tok) {
		t.Fatal("la lista no debe repetir el secreto")
	}
	// El token abre el servidor SCIM de su organización.
	expect(t, scimDo(t, e, "GET", "/scim/v2/equipo/ServiceProviderConfig", tok, ""), 200, "patch")
	// Tras usarlo, la pantalla muestra «Usado» y el evento queda en la auditoría de la organización.
	expect(t, e.get(t, "/orgs/equipo/seguridad/scim"), 200, "Usado")
	expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, "Creó un token SCIM")

	// Entradas inválidas vuelven con un aviso y no crean nada.
	for name, f := range map[string]url.Values{
		"sin nombre":      {"nombre": {" "}, "dias": {"30"}, "rol": {"reader"}},
		"más de 90 días":  {"nombre": {"x"}, "dias": {"91"}, "rol": {"reader"}},
		"días que no son": {"nombre": {"x"}, "dias": {"mucho"}, "rol": {"reader"}},
		"rol de dueño":    {"nombre": {"x"}, "dias": {"30"}, "rol": {"owner"}},
		"rol inventado":   {"nombre": {"x"}, "dias": {"30"}, "rol": {"dios"}},
	} {
		if w := e.cpost(t, "/orgs/equipo/seguridad/scim/tokens", f); w.Code != http.StatusSeeOther {
			t.Errorf("%s: %d, se esperaba el aviso con redirección", name, w.Code)
		}
	}
	if n := strings.Count(body(e.get(t, "/orgs/equipo/seguridad/scim")), "Revocar el token"); n != 1 {
		t.Errorf("solo existe el token de Okta: %d botones Revocar", n)
	}

	// Revocar desde la pantalla lo deja sin efecto en el servidor SCIM.
	var id string
	if err := e.pool(t).QueryRow(context.Background(), "SELECT id::text FROM scim_tokens WHERE name = 'Okta'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/orgs/equipo/seguridad/scim/tokens/"+id+"/revocar", nil), http.StatusSeeOther)
	if w := scimDo(t, e, "GET", "/scim/v2/equipo/Users", tok, ""); w.Code != 401 {
		t.Errorf("token revocado: %d", w.Code)
	}
	expect(t, e.get(t, "/orgs/equipo/seguridad/scim"), 200, "Se rechazó un token SCIM", "Rechazado")
	expect(t, e.cpost(t, "/orgs/equipo/seguridad/scim/tokens/no-es-uuid/revocar", nil), 404)
}

func TestScimPantallaSoloParaDuenos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	for handle, role := range map[string]authz.Role{"marta": authz.RoleMaintainer, "lucas": authz.RoleReader} {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: string(role)}); err != nil {
			t.Fatal(err)
		}
		e.sessionFor(t, u.ID)
		if w := e.get(t, "/orgs/equipo/seguridad/scim"); w.Code != 404 {
			t.Errorf("%s no ve la pantalla de SCIM: %d", handle, w.Code)
		}
		if w := e.cpost(t, "/orgs/equipo/seguridad/scim/tokens", url.Values{"nombre": {"x"}, "dias": {"30"}, "rol": {"reader"}}); w.Code != 404 {
			t.Errorf("%s no crea tokens SCIM: %d", handle, w.Code)
		}
	}
	if n := countRows(t, e, "SELECT count(*) FROM scim_tokens"); n != 0 {
		t.Errorf("nadie sin permiso dejó tokens: %d", n)
	}
	// Sin sesión, ni la pantalla ni el POST (y una organización privada ni existe).
	setOrgPrivate(t, e, "equipo", true)
	e.cookie = nil
	if w := e.get(t, "/orgs/equipo/seguridad/scim"); w.Code != http.StatusNotFound {
		t.Errorf("sin sesión, una organización que no se ve no existe: %d", w.Code)
	}
}

func countRows(t *testing.T, e *env, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool(t).QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestScimAutenticacionDelServidor(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	if _, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"}); err != nil {
		t.Fatal(err)
	}
	tok := scimNewToken(t, e, "equipo", "Okta")
	other := scimRawToken(t, e, "otra", 0, time.Hour, false)
	expired := scimRawToken(t, e, "equipo", 48*time.Hour, time.Hour, false)
	revoked := scimRawToken(t, e, "equipo", time.Hour, 24*time.Hour, true)

	w := scimDo(t, e, "GET", "/scim/v2/equipo/Users", tok, "")
	expect(t, w, 200, "totalResults")
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/scim+json") {
		t.Errorf("tipo de contenido: %q", ct)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("las respuestas SCIM no se guardan: %q", cc)
	}
	bodies := map[string]bool{}
	for name, c := range map[string]struct{ path, token string }{
		"sin token":                  {"/scim/v2/equipo/Users", ""},
		"token de otra organización": {"/scim/v2/equipo/Users", other},
		"el de equipo en otra":       {"/scim/v2/otra/Users", tok},
		"vencido":                    {"/scim/v2/equipo/Users", expired},
		"revocado":                   {"/scim/v2/equipo/Users", revoked},
		"mal formado":                {"/scim/v2/equipo/Users", "jh_scim_corto"},
		"un token de API":            {"/scim/v2/equipo/Users", "jh_pat_" + secret.Random(40)},
		"organización inexistente":   {"/scim/v2/no-existe/Users", tok},
	} {
		w := scimDo(t, e, "GET", c.path, c.token, "")
		if w.Code != 401 {
			t.Errorf("%s: %d, se esperaba 401", name, w.Code)
			continue
		}
		if w.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s: falta WWW-Authenticate", name)
		}
		bodies[w.Body.String()] = true
	}
	if len(bodies) != 1 {
		t.Errorf("el 401 debe ser idéntico en todos los casos (no revela qué organizaciones o tokens existen): %d variantes", len(bodies))
	}
	// El token en la dirección se rechaza (acabaría en los registros).
	if w := scimDo(t, e, "GET", "/scim/v2/equipo/Users?access_token="+tok, "", ""); w.Code != 400 {
		t.Errorf("token en la dirección: %d", w.Code)
	}
	// Una sesión de navegador no sirve para SCIM.
	r := httptest.NewRequest("GET", "http://localhost:8080/scim/v2/equipo/Users", nil)
	r.AddCookie(e.cookie)
	rw := httptest.NewRecorder()
	e.h.ServeHTTP(rw, r)
	if rw.Code != 401 {
		t.Errorf("la cookie de sesión no autentica SCIM: %d", rw.Code)
	}
	// El token SCIM no abre la API ni la web.
	if code, _ := e.api(t, "/api/v1/user", tok); code != 401 {
		t.Errorf("un token SCIM en /api/v1: %d", code)
	}
	// Solo quedan anotados los que fueron de la organización (vencido y revocado): el resto no escribe en la auditoría de nadie.
	// Los dos son el mismo rechazo (misma dirección, sin cuenta ni detalle): una línea, y el segundo va al resumen.
	if n := countRows(t, e, "SELECT count(*) FROM audit_events WHERE action = 'scim.token.rejected'"); n != 1 {
		t.Errorf("rechazos en la auditoría: %d, se esperaba 1", n)
	}
}

func TestScimAltaPatchYBajaPorHTTP(t *testing.T) {
	e := newEnv(t, registroPorInvitacion)
	e.login(t)
	tok := scimNewToken(t, e, "equipo", "Okta")
	alta := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],
		"userName":"bea@equipo.test","externalId":"00u-bea","displayName":"Bea Ruiz","emails":[{"value":"bea@equipo.test","primary":true}],"active":true}`

	// Sin el dominio verificado, el directorio no crea cuentas con sus correos.
	expect(t, scimDo(t, e, "POST", "/scim/v2/equipo/Users", tok, alta), 403, "tenga verificado")
	if n := countRows(t, e, "SELECT count(*) FROM users WHERE lower(email) = 'bea@equipo.test'"); n != 0 {
		t.Fatalf("alta sin dominio verificado: %d cuentas", n)
	}
	scimVerificarDominio(t, e, "equipo", "equipo.test")

	// Con el registro cerrado, el dominio verificado no basta: el directorio no crea cuentas.
	cerrada := newEnv(t)
	cerrada.login(t)
	scimVerificarDominio(t, cerrada, "equipo", "equipo.test")
	expect(t, scimDo(t, cerrada, "POST", "/scim/v2/equipo/Users", scimNewToken(t, cerrada, "equipo", "Okta"), alta), 403, "no admite cuentas nuevas")
	if n := countRows(t, cerrada, "SELECT count(*) FROM users WHERE lower(email) = 'bea@equipo.test'"); n != 0 {
		t.Fatalf("alta con el registro cerrado: %d cuentas", n)
	}

	w := scimDo(t, e, "POST", "/scim/v2/equipo/Users", tok, alta)
	expect(t, w, 201)
	if w.Header().Get("Location") == "" || w.Header().Get("ETag") == "" {
		t.Errorf("el alta devuelve Location y ETag: %v", w.Header())
	}
	u := scimJSON(t, w)
	id, _ := u["id"].(string)
	if id == "" || u["userName"] != "bea@equipo.test" || u["active"] != true {
		t.Fatalf("usuario creado: %v", u)
	}
	beaID := mustUser(t, e, "bea").ID
	org, _ := e.q.GetOrgBySlug(context.Background(), "equipo")
	if r, err := e.q.GetOrgMemberRole(context.Background(), store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: beaID}); err != nil || r != "contributor" {
		t.Fatalf("Bea entra con el rol por defecto del token: %q %v", r, err)
	}
	// Repetir el alta: 409.
	w = scimDo(t, e, "POST", "/scim/v2/equipo/Users", tok, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"bea@equipo.test"}`)
	expect(t, w, 409, "uniqueness")
	// Buscar por filtro.
	expect(t, scimDo(t, e, "GET", "/scim/v2/equipo/Users?filter="+url.QueryEscape(`userName eq "bea@equipo.test"`), tok, ""), 200, `"totalResults":1`)

	// Desactivar con PATCH active=false: deja de ser miembro, la cuenta sigue.
	patch := `{"schemas":["` + scimPatchOp + `"],"Operations":[{"op":"replace","path":"active","value":false}]}`
	w = scimDo(t, e, "PATCH", "/scim/v2/equipo/Users/"+id, tok, patch)
	expect(t, w, 200)
	if scimJSON(t, w)["active"] != false {
		t.Errorf("tras el PATCH, active=false: %s", w.Body.String())
	}
	if _, err := e.q.GetOrgMemberRole(context.Background(), store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: beaID}); err == nil {
		t.Error("desactivada: ya no es miembro")
	}
	if _, err := e.q.GetUser(context.Background(), beaID); err != nil {
		t.Errorf("la cuenta no se borra: %v", err)
	}
	// If-Match con una versión vieja no escribe nada (412).
	w = scimDo(t, e, "GET", "/scim/v2/equipo/Users/"+id, tok, "")
	expect(t, w, 200)
	r := httptest.NewRequest("PATCH", "http://localhost:8080/scim/v2/equipo/Users/"+id, strings.NewReader(`{"schemas":["`+scimPatchOp+`"],"Operations":[{"op":"replace","path":"active","value":true}]}`))
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("If-Match", `W/"viejo"`)
	rw := httptest.NewRecorder()
	e.h.ServeHTTP(rw, r)
	if rw.Code != 412 {
		t.Errorf("If-Match viejo: %d", rw.Code)
	}
	if _, err := e.q.GetOrgMemberRole(context.Background(), store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: beaID}); err == nil {
		t.Error("el 412 no debe haber reactivado a nadie")
	}
	// Reactivar y DELETE (que también desactiva y es repetible).
	expect(t, scimDo(t, e, "PATCH", "/scim/v2/equipo/Users/"+id, tok, strings.Replace(patch, "false", "true", 1)), 200)
	if code := scimDo(t, e, "DELETE", "/scim/v2/equipo/Users/"+id, tok, "").Code; code != 204 {
		t.Errorf("DELETE: %d", code)
	}
	if code := scimDo(t, e, "DELETE", "/scim/v2/equipo/Users/"+id, tok, "").Code; code != 204 {
		t.Errorf("DELETE repetido: %d", code)
	}
	if _, err := e.q.GetUser(context.Background(), beaID); err != nil {
		t.Errorf("DELETE no borra la cuenta: %v", err)
	}
	// Un id que no existe o que no es un uuid: 404.
	for _, p := range []string{"/scim/v2/equipo/Users/00000000-0000-0000-0000-000000000000", "/scim/v2/equipo/Users/no-es-uuid"} {
		if code := scimDo(t, e, "GET", p, tok, "").Code; code != 404 {
			t.Errorf("%s: %d", p, code)
		}
	}
	// La auditoría de la organización dice qué hizo el proveedor, con el nombre del token.
	b := expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, "SCIM dio de alta a una persona", "SCIM desactivó a una persona")
	if !strings.Contains(b, "Okta") {
		t.Error("la auditoría nombra el token que hizo el cambio")
	}
}

func TestScimNoTocaALosDuenos(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana es dueña de «equipo»
	tok := scimNewToken(t, e, "equipo", "Okta")

	// Enlazar a la dueña por su correo es posible; cambiarle el rol o desactivarla, no.
	ana := mustUser(t, e, "ana")
	email := "ana@equipo.test"
	if err := e.q.SetUserEmail(context.Background(), store.SetUserEmailParams{ID: ana.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	w := scimDo(t, e, "POST", "/scim/v2/equipo/Users", tok, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"ana@equipo.test","externalId":"00u-ana"}`)
	expect(t, w, 201)
	id, _ := scimJSON(t, w)["id"].(string)
	if id != ana.ID.String() {
		t.Fatalf("debe enlazar a la cuenta de Ana, no crear otra: %s", id)
	}
	if countRows(t, e, "SELECT count(*) FROM users WHERE lower(email) = 'ana@equipo.test'") != 1 {
		t.Error("el correo sigue en una sola cuenta")
	}
	off := `{"schemas":["` + scimPatchOp + `"],"Operations":[{"op":"replace","path":"active","value":false}]}`
	if code := scimDo(t, e, "PATCH", "/scim/v2/equipo/Users/"+id, tok, off).Code; code != 403 {
		t.Errorf("desactivar a una dueña: %d", code)
	}
	if code := scimDo(t, e, "DELETE", "/scim/v2/equipo/Users/"+id, tok, "").Code; code != 403 {
		t.Errorf("DELETE sobre una dueña: %d", code)
	}
	// Crear a alguien con el rol de dueño: 400.
	w = scimDo(t, e, "POST", "/scim/v2/equipo/Users", tok, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"jefe@equipo.test","roles":[{"value":"owner"}]}`)
	if w.Code != 400 {
		t.Errorf("alta con rol de dueño: %d %.200s", w.Code, w.Body.String())
	}
	org, _ := e.q.GetOrgBySlug(context.Background(), "equipo")
	if r, _ := e.q.GetOrgMemberRole(context.Background(), store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: ana.ID}); r != "owner" {
		t.Errorf("Ana sigue siendo dueña: %q", r)
	}
	// Sigue pudiendo abrir sus pantallas.
	expect(t, e.get(t, "/orgs/equipo/seguridad/scim"), 200)
}

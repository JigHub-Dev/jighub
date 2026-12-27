package web_test

// Flujo de dispositivo y runners (P16 §6.1 y §6.2) por las rutas de verdad y en modo nube, con la RLS encendida: dos
// organizaciones, permisos cruzados, código caducado, adivinar códigos, refresco reutilizado, DPoP de otra clave y revocación.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

var b64url = base64.RawURLEncoding

// maquina es el lado del cliente: una clave Ed25519 con la que firma sus pruebas DPoP (lo que hará `jig`).
type maquina struct {
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
	ip   string
}

func nuevaMaquina(t *testing.T, ip string) maquina {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return maquina{priv: priv, pub: pub, ip: ip}
}

func (m maquina) proof(method, htu string) string {
	hdr, _ := json.Marshal(map[string]any{"typ": "dpop+jwt", "alg": "Ed25519", "jwk": map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64url.EncodeToString(m.pub)}})
	claims, _ := json.Marshal(map[string]any{"jti": uuid.NewString(), "htm": method, "htu": htu, "iat": time.Now().Unix()})
	signing := b64url.EncodeToString(hdr) + "." + b64url.EncodeToString(claims)
	return signing + "." + b64url.EncodeToString(ed25519.Sign(m.priv, []byte(signing)))
}

func (m maquina) thumbprint() string {
	sum := sha256.Sum256([]byte(`{"crv":"Ed25519","kty":"OKP","x":"` + b64url.EncodeToString(m.pub) + `"}`))
	return b64url.EncodeToString(sum[:])
}

type devEnv struct {
	*env
	equipo, acme store.Organization
	jig, secreto store.Project
	sessions     map[string]*http.Cookie
}

func newDeviceEnv(t *testing.T) *devEnv {
	t.Helper()
	return newDeviceEnvAt(t, "")
}

// newDeviceEnvAt es la misma instalación con jigd expuesto en esa dirección pública (vacía: sin exponer).
func newDeviceEnvAt(t *testing.T, jigdPublic string, set ...func(*config.Config)) *devEnv {
	t.Helper()
	ctx := context.Background()
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	cfg := config.Config{Mode: config.ModeCloud, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, DataDir: t.TempDir(), JigdAudiences: []string{"jigd"}, JigdPublicURL: jigdPublic}
	for _, f := range set {
		f(&cfg)
	}
	srv, err := web.New(rls.Maintenance(ctx, "prueba: arranque"), cfg, app, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(rls.Maintenance(ctx, "prueba: arranque"))
	q := store.New(admin)
	svc, _ := auth.New(admin, q, cfg.BaseURL, false)
	e := &devEnv{env: &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: admin}, sessions: map[string]*http.Cookie{}}
	if e.equipo, err = q.GetOrgBySlug(ctx, "equipo"); err != nil {
		t.Fatal(err)
	}
	if e.acme, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	project := func(org uuid.UUID, slug string) store.Project {
		p, err := q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: org, Slug: slug})
		if err == nil {
			return p
		}
		p, err = q.CreateProject(ctx, store.CreateProjectParams{OrgID: org, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	e.jig, e.secreto = project(e.equipo.ID, "jig"), project(e.acme.ID, "secreto")
	// ana dirige «equipo»; beto contribuye en él; carla dirige «acme».
	for _, m := range []struct {
		handle, role string
		org          uuid.UUID
	}{{"ana", "owner", e.equipo.ID}, {"beto", "reader", e.equipo.ID}, {"carla", "owner", e.acme.ID}} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: m.handle, DisplayName: m.handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: m.org, UserID: u.ID, Role: m.role}); err != nil {
			t.Fatal(err)
		}
	}
	e.role(t, "beto", e.jig, "contributor")
	e.as(t, "ana")
	return e
}

func (e *devEnv) as(t *testing.T, handle string) {
	t.Helper()
	if c, ok := e.sessions[handle]; ok {
		e.cookie = c
		return
	}
	e.sessionFor(t, mustUser(t, e.env, handle).ID)
	e.sessions[handle] = e.cookie
}

func (e *devEnv) role(t *testing.T, handle string, p store.Project, role string) {
	t.Helper()
	ana := mustUser(t, e.env, handle)
	if err := e.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &ana.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}

// oauth hace un POST de máquina: sin cookie ni Origin, con la prueba DPoP que se le dé.
func (e *devEnv) oauth(t *testing.T, path, ip, proof string, form url.Values) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, origin+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = ip + ":40000"
	if proof != "" {
		r.Header.Set("DPoP", proof)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (e *devEnv) begin(t *testing.T, m maquina, client string) (device, user string) {
	t.Helper()
	code, out := e.oauth(t, "/oauth/device_authorization", m.ip, m.proof("POST", origin+"/oauth/device_authorization"),
		url.Values{"client_id": {client}, "machine_name": {"mini de pruebas"}, "machine_os": {"macOS"}})
	if code != 200 {
		t.Fatalf("device_authorization: %d %v", code, out)
	}
	if out["verification_uri"] != origin+"/dispositivo" || out["verification_uri_complete"] != nil || out["interval"] != float64(5) || out["expires_in"] != float64(600) {
		t.Fatalf("respuesta: %v", out)
	}
	return out["device_code"].(string), out["user_code"].(string)
}

func (e *devEnv) poll(t *testing.T, m maquina, client, device string) (int, map[string]any) {
	t.Helper()
	return e.oauth(t, "/oauth/token", m.ip, m.proof("POST", origin+"/oauth/token"),
		url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "client_id": {client}, "device_code": {device}})
}

func (e *devEnv) refresh(t *testing.T, m maquina, client, token string) (int, map[string]any) {
	t.Helper()
	return e.oauth(t, "/oauth/token", m.ip, m.proof("POST", origin+"/oauth/token"),
		url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {token}})
}

func jwtClaims(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	tok, _ := out["access_token"].(string)
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("no es un JWT: %v", out)
	}
	raw, err := b64url.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func want(t *testing.T, got int, out map[string]any, code int, oauthError string) {
	t.Helper()
	if got != code || out["error"] != oauthError {
		t.Fatalf("esperaba %d %s, llegó %d %v", code, oauthError, got, out)
	}
}

func TestJigLoginDesdeOtraMaquina(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.7")
	device, user := e.begin(t, m, "jig")
	if !regexp.MustCompile(`^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`).MatchString(user) {
		t.Fatalf("código %q", user)
	}

	got, out := e.poll(t, m, "jig", device)
	want(t, got, out, 400, "authorization_pending")
	got, out = e.poll(t, m, "jig", device)
	want(t, got, out, 400, "slow_down")

	// Ningún enlace rellena el código: la página solo tiene la caja vacía.
	b := expect(t, e.get(t, "/dispositivo?user_code="+user), 200, "Conectar una máquina", `name="user_code"`)
	if strings.Contains(b, user) {
		t.Error("el código de la dirección no puede rellenar la caja")
	}
	b = expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {strings.ToLower(user)}}), 200,
		"203.0.113.7", "no es la tuya", "mini de pruebas", "equipo/jig", `value="project.land"`)
	if !regexp.MustCompile(`value="project.land"\s+checked`).MatchString(b) {
		t.Error("para jig, «Entrar cambios al tronco» sale marcada")
	}
	if strings.Contains(b, "acme/secreto") {
		t.Error("ana no ve acme: no se le puede ofrecer")
	}
	// Sin «confirma que eres tú» no se aprueba nada (con TOTP la cuenta tiene con qué confirmar).
	e.activarTOTP(t)
	recent := e.cookie
	e.cookie = e.sesionSinConfirmar(t, "ana")
	form := url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"algunos"}, "proyecto": {e.jig.ID.String()}}
	expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, pideConfirmar)
	if n := e.cuenta(t, `SELECT count(*) FROM oauth_grants WHERE jkt <> ''`); n != 0 {
		t.Fatal("aprobó sin confirmar")
	}
	e.cookie = recent
	// Un proyecto que ana no puede ver no se puede colar a mano.
	bad := url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"algunos"}, "proyecto": {e.secreto.ID.String()}}
	expect(t, e.cpost(t, "/dispositivo/aprobar", bad), 400, "Solo puedes dar acceso a proyectos")
	expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, "Máquina conectada")
	// El código ya no sirve para nadie más.
	expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 404, "no existe o ya venció")

	got, out = e.poll(t, m, "jig", device)
	if got != 200 || out["token_type"] != "DPoP" || out["expires_in"] != float64(300) {
		t.Fatalf("recoger: %d %v", got, out)
	}
	c := jwtClaims(t, out)
	if c["sub"] != "ana" || c["aud"] != "jigd" || c["iss"] != origin || c["scope"] != "project:jig:land project:jig:read project:jig:verify_now" ||
		c["cnf"].(map[string]any)["jkt"] != m.thumbprint() || c["exp"].(float64)-c["iat"].(float64) != 300 {
		t.Fatalf("reclamaciones: %v", c)
	}
	if c["responsible"] != "user:"+mustUser(t, e.env, "ana").ID.String() || c["responsible_kind"] != "person" {
		t.Fatalf("responsible de una persona: %v", c["responsible"])
	}
	got, again := e.poll(t, m, "jig", device)
	want(t, got, again, 400, "invalid_grant")
	first := out["refresh_token"].(string)

	// Otra clave no usa el refresco, y no lo gasta.
	thief := nuevaMaquina(t, "198.51.100.66")
	got, out = e.refresh(t, thief, "jig", first)
	want(t, got, out, 400, "invalid_grant")
	got, out = e.oauth(t, "/oauth/token", m.ip, "", url.Values{"grant_type": {"refresh_token"}, "client_id": {"jig"}, "refresh_token": {first}})
	want(t, got, out, 400, "invalid_dpop_proof")
	got, out = e.refresh(t, m, "jig", first)
	if got != 200 {
		t.Fatalf("refresco: %d %v", got, out)
	}
	second := out["refresh_token"].(string)
	if second == first || jwtClaims(t, out)["sub"] != "ana" {
		t.Fatalf("no rotó: %v", out)
	}
	// El usado otra vez: se cierra la sesión entera y se avisa.
	got, out = e.refresh(t, m, "jig", first)
	want(t, got, out, 400, "invalid_grant")
	got, out = e.refresh(t, m, "jig", second)
	want(t, got, out, 400, "invalid_grant")
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'device.reuse_detected'`); n != 1 {
		t.Errorf("eventos de reutilización: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'device.approved' AND org_id = $1`, e.equipo.ID); n != 1 {
		t.Errorf("auditoría de la aprobación: %d", n)
	}
	b = expect(t, e.get(t, "/ajustes/maquinas"), 200, "Sesiones de jig", "Ninguna.")
	// Y no aparece entre las aplicaciones de terceros.
	expect(t, e.get(t, "/ajustes/aplicaciones"), 200, "Ninguna aplicación usa tu cuenta")
}

func TestRevocarUnaSesionYMetadatos(t *testing.T) {
	e := newDeviceEnv(t)
	code, meta := e.api(t, "/.well-known/oauth-authorization-server", "")
	grants, _ := meta["grant_types_supported"].([]any)
	if code != 200 || meta["device_authorization_endpoint"] != origin+"/oauth/device_authorization" ||
		!slices.Contains(grants, any("urn:ietf:params:oauth:grant-type:device_code")) {
		t.Fatalf("metadatos: %v", meta)
	}
	m := nuevaMaquina(t, "203.0.113.8")
	device, user := e.begin(t, m, "jig")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "alcance": {"todo"}}), 200, "Máquina conectada")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 || jwtClaims(t, out)["scope"] != "project:jig:read" {
		t.Fatalf("solo lectura: %d %v", got, out)
	}
	var id uuid.UUID
	if err := e.pl.QueryRow(context.Background(), `SELECT id FROM oauth_grants WHERE jkt <> ''`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	revoke := "/ajustes/maquinas/sesiones/" + id.String() + "/revocar"
	e.as(t, "carla") // de otra organización: ni la ve ni la cierra
	if b := body(e.get(t, "/ajustes/maquinas")); strings.Contains(b, "mini de pruebas") {
		t.Error("carla ve la máquina de ana")
	}
	e.cpost(t, revoke, url.Values{})
	got, out = e.refresh(t, m, "jig", out["refresh_token"].(string))
	if got != 200 {
		t.Fatalf("carla no debió cerrarla: %d %v", got, out)
	}
	e.as(t, "ana")
	expect(t, e.get(t, "/ajustes/maquinas"), 200, "mini de pruebas", "@ana", "Todos los proyectos")
	e.cpost(t, revoke, url.Values{})
	got, out = e.refresh(t, m, "jig", out["refresh_token"].(string))
	want(t, got, out, 400, "invalid_grant")
}

func TestCodigoVencidoRechazadoYAdivinado(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.9")
	device, user := e.begin(t, m, "jig")
	e.sql(t, `UPDATE device_codes SET expires_at = now() - interval '1 second'`)
	expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 404, "no existe o ya venció")
	got, out := e.poll(t, m, "jig", device)
	want(t, got, out, 400, "expired_token")

	m2 := nuevaMaquina(t, "203.0.113.10")
	device, user = e.begin(t, m2, "jig")
	expect(t, e.cpost(t, "/dispositivo/rechazar", url.Values{"user_code": {user}}), 200, "Petición rechazada")
	got, out = e.poll(t, m2, "jig", device)
	want(t, got, out, 400, "access_denied")

	// Sin DPoP, con un cliente que no es de jig o con una clave ajena no hay código ni token.
	got, out = e.oauth(t, "/oauth/device_authorization", m.ip, "", url.Values{"client_id": {"jig"}})
	want(t, got, out, 400, "invalid_dpop_proof")
	got, out = e.oauth(t, "/oauth/device_authorization", m.ip, m.proof("POST", origin+"/oauth/token"), url.Values{"client_id": {"jig"}})
	want(t, got, out, 400, "invalid_dpop_proof")
	device, user = e.begin(t, m, "jig")
	got, out = e.poll(t, nuevaMaquina(t, m.ip), "jig", device)
	want(t, got, out, 400, "invalid_grant")

	// Adivinar: el intento vencido de antes ya cuenta; al pasar de 10 fallos ni el código bueno entra.
	for i := 0; i < 9; i++ {
		expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {"BBBB-BBB" + string("CDFGHJKLM"[i])}}), 404)
	}
	spent := e.cpost(t, "/dispositivo", url.Values{"user_code": {user}})
	expect(t, spent, 429, "Demasiados códigos", "el máximo es de 10 cada 15 minutos con tu cuenta")
	if spent.Header().Get("Retry-After") == "" {
		t.Error("el tope de códigos no dice cuánto esperar")
	}
}

func TestRunnerRegistroProyectosYRevocacion(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.20")
	device, user := e.begin(t, m, "jig-runner")

	// beto solo contribuye: no administra ningún proyecto que dar.
	e.as(t, "beto")
	expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "No administras ningún proyecto")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "nombre": {"robo"}, "proyecto": {e.jig.ID.String()}}), 400, "Solo puedes dar a un runner proyectos que administras")

	// Quien administra en dos organizaciones no puede mezclarlas en un runner.
	e.as(t, "ana")
	ana := mustUser(t, e.env, "ana")
	if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: e.acme.ID, UserID: ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	e.role(t, "ana", e.secreto, "maintainer")
	both := url.Values{"user_code": {user}, "nombre": {"mini"}, "proyecto": {e.jig.ID.String(), e.secreto.ID.String()}}
	expect(t, e.cpost(t, "/dispositivo/aprobar", both), 400, "de una sola organización")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "nombre": {"mini"}, "proyecto": {e.jig.ID.String()}}), 200, "Runner registrado")

	got, out := e.poll(t, m, "jig-runner", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	c := jwtClaims(t, out)
	sub, _ := c["sub"].(string)
	if !strings.HasPrefix(sub, "runner:") || c["scope"] != "project:jig:run" || c["responsible"] != "org:"+e.jig.OrgID.String() || c["responsible_kind"] != "org" || c["human"] != "ana" || c["human_id"] != ana.ID.String() || c["runner_name"] != "mini" || c["kind"] != "runner" {
		t.Fatalf("reclamaciones: %v", c)
	}
	// El `group` es el que jig compara con el del proyecto (tokens.JigGroup arma los dos).
	iss, _ := c["iss"].(string)
	if want := iss + " org:org:" + e.jig.OrgID.String(); c["group"] != want || tokens.JigGroup(iss, "org:"+e.jig.OrgID.String()) != want {
		t.Fatalf("group del runner: %v, se esperaba %q", c["group"], want)
	}
	id := strings.TrimPrefix(sub, "runner:")
	base := "/ajustes/maquinas/runners/" + id
	expect(t, e.get(t, "/ajustes/maquinas"), 200, "mini", "equipo/jig", "Último token")
	expect(t, e.get(t, base), 200, "Proyectos que puede probar", "equipo/jig")

	// Otras personas: ni beto (misma organización, sin mandar en ella) ni carla (otra) lo ven ni lo tocan.
	for _, who := range []string{"beto", "carla"} {
		e.as(t, who)
		expect(t, e.get(t, base), 404)
		e.cpost(t, base+"/revocar", url.Values{})
		e.cpost(t, base+"/proyectos", url.Values{"proyecto": {e.secreto.ID.String()}})
		e.cpost(t, base+"/proyectos/"+e.jig.ID.String()+"/quitar", url.Values{})
		if n := e.cuenta(t, `SELECT count(*) FROM runner_projects`); n != 1 {
			t.Fatalf("%s cambió los proyectos: %d", who, n)
		}
	}
	e.as(t, "ana")
	// El proyecto de otra organización no entra, aunque lo administre.
	e.cpost(t, base+"/proyectos", url.Values{"proyecto": {e.secreto.ID.String()}})
	if n := e.cuenta(t, `SELECT count(*) FROM runner_projects`); n != 1 {
		t.Fatalf("entró un proyecto de otra organización: %d", n)
	}
	// Quitar y volver a asignar cambia el alcance del siguiente token.
	e.cpost(t, base+"/proyectos/"+e.jig.ID.String()+"/quitar", url.Values{})
	// Se dice por qué una vez, sin gastar el refresco; después, un alcance que no abre nada: `jig runner` no repite el 403 de jig.
	refresh := out["refresh_token"].(string)
	got, out = e.refresh(t, m, "jig-runner", refresh)
	if why, _ := out["error"].(string); got != 400 || !strings.Contains(why, "ningún proyecto asignado") || !strings.Contains(why, origin+"/ajustes/maquinas") {
		t.Fatalf("sin proyectos, el motivo: %d %v", got, out)
	}
	got, out = e.refresh(t, m, "jig-runner", refresh)
	if got != 200 {
		t.Fatalf("sin proyectos: %d %v", got, out)
	}
	if s, _ := jwtClaims(t, out)["scope"].(string); !strings.HasPrefix(s, "project:jighub-sin-proyecto-") || !strings.HasSuffix(s, ":run") || strings.Contains(s, " ") {
		t.Fatalf("sin proyectos, el alcance: %q", s)
	}
	e.cpost(t, base+"/proyectos", url.Values{"proyecto": {e.jig.ID.String()}})
	got, out = e.refresh(t, m, "jig-runner", out["refresh_token"].(string))
	if got != 200 || jwtClaims(t, out)["scope"] != "project:jig:run" {
		t.Fatalf("reasignado: %d %v", got, out)
	}
	// Revocar: no se renueva más y queda auditado en la organización.
	e.cpost(t, base+"/revocar", url.Values{})
	lastJigd.mu.Lock()
	// jigd conoce al runner por su `sub` entero: con otro nombre contesta que sí y no revoca nada.
	if len(lastJigd.revoked) != 1 || lastJigd.revoked[0] != sub {
		t.Errorf("runner_revoke = %v, se esperaba %s", lastJigd.revoked, sub)
	}
	lastJigd.mu.Unlock()
	got, out = e.refresh(t, m, "jig-runner", out["refresh_token"].(string))
	want(t, got, out, 400, "invalid_grant")
	expect(t, e.get(t, base), 404)
	for _, action := range []string{"runner.registered", "runner.project_removed", "runner.project_added", "runner.revoked"} {
		if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = $1 AND org_id = $2`, action, e.equipo.ID); n != 1 {
			t.Errorf("%s: %d", action, n)
		}
	}
}

func TestCerrarDesdeLaMaquinaRevocaElRunner(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.30")
	device, user := e.begin(t, m, "jig-runner")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "nombre": {"mini"}, "proyecto": {e.jig.ID.String()}}), 200, "Runner registrado")
	got, out := e.poll(t, m, "jig-runner", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	code, _ := e.oauth(t, "/oauth/revoke", m.ip, "", url.Values{"client_id": {"jig-runner"}, "token": {out["refresh_token"].(string)}})
	if code != 200 || e.cuenta(t, `SELECT count(*) FROM runners WHERE revoked_at IS NOT NULL`) != 1 {
		t.Fatalf("revocar desde la máquina: %d", code)
	}
}

func TestAgenteConResponsable(t *testing.T) {
	e := newDeviceEnv(t)
	ctx := context.Background()
	beto := mustUser(t, e.env, "beto")
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-beto", DisplayName: "bot", ResponsibleUserID: &beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	m := nuevaMaquina(t, "203.0.113.40")
	lie := url.Values{"client_id": {"jig"}, "agent": {"bot-beto"}, "responsible": {"user:" + uuid.NewString()}, "human": {"ana"}, "sub": {"ana"}}
	code, out := e.oauth(t, "/oauth/device_authorization", m.ip, m.proof("POST", origin+"/oauth/device_authorization"), lie)
	if code != 200 {
		t.Fatalf("device_authorization: %d %v", code, out)
	}
	device, user := out["device_code"].(string), out["user_code"].(string)
	form := url.Values{"user_code": {user}, "como": {bot.ID.String()}, "permiso": {"project.land"}, "alcance": {"algunos"}, "proyecto": {e.jig.ID.String()}}
	// ana no responde por el agente de beto (aunque administre la organización, el agente es de él).
	e.sql(t, `UPDATE users SET is_instance_admin = false WHERE handle = 'ana'`)
	expect(t, e.cpost(t, "/dispositivo/aprobar", form), 400, "No respondes por ese agente")
	e.as(t, "beto")
	expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "@bot-beto")
	expect(t, e.cpost(t, "/dispositivo/aprobar", form), 400, "no tiene acceso a ninguno")
	// El agente como mantenedor puede más que beto (contribuidor): el token se queda en lo de beto.
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.equipo.ID, ProjectID: e.jig.ID, UserID: &bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, "Máquina conectada", "@bot-beto")
	lie.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	lie.Set("device_code", device)
	got, out := e.oauth(t, "/oauth/token", m.ip, m.proof("POST", origin+"/oauth/token"), lie)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	c := jwtClaims(t, out)
	if c["sub"] != "bot-beto" || c["responsible"] != "user:"+beto.ID.String() || c["responsible_kind"] != "person" || c["kind"] != "agent" || c["scope"] != "project:jig:land project:jig:read" {
		t.Fatalf("reclamaciones: %v", c)
	}
	// Quien aprobó pierde el permiso: el agente lo pierde con él.
	e.role(t, "beto", e.jig, "reader")
	got, out = e.refresh(t, m, "jig", out["refresh_token"].(string))
	if got != 200 || jwtClaims(t, out)["scope"] != "project:jig:read" || jwtClaims(t, out)["responsible"] != "user:"+beto.ID.String() {
		t.Fatalf("recorte: %d %v", got, out)
	}
	e.sql(t, `UPDATE users SET disabled_at = now() WHERE handle = 'beto'`)
	got, out = e.refresh(t, m, "jig", out["refresh_token"].(string))
	want(t, got, out, 400, "invalid_grant")
}

// El agente de una organización hereda los avisos de la organización, no los de quien aprobó su máquina.
func TestAgenteDeOrganizacion(t *testing.T) {
	e := newDeviceEnv(t)
	if _, err := e.q.CreateAgent(context.Background(), store.CreateAgentParams{Handle: "bot-equipo", DisplayName: "bot", ResponsibleOrgID: &e.equipo.ID}); err != nil {
		t.Fatal(err)
	}
	bot := mustUser(t, e.env, "bot-equipo")
	e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) VALUES ($1, $2, $3, 'contributor')`, e.equipo.ID, e.jig.ID, bot.ID)
	m := nuevaMaquina(t, "203.0.113.41")
	device, user := e.begin(t, m, "jig")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "como": {bot.ID.String()}, "permiso": {"project.land"}, "alcance": {"todo"}}), 200, "Máquina conectada", "@bot-equipo")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	if c := jwtClaims(t, out); c["responsible"] != "org:"+e.equipo.ID.String() || c["responsible_kind"] != "org" || c["human"] != nil || c["scope"] != "project:jig:land project:jig:read" {
		t.Fatalf("reclamaciones: %v", c)
	}
}

// Pasado el tope de días, la sesión de máquina no se renueva sin alcances: pide volver a entrar y no gasta el refresco.
func TestRefrescoPasadoElTopeDeDiasPideEntrarOtraVez(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.7")
	device, user := e.begin(t, m, "jig")
	expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "equipo/jig")
	form := url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"algunos"}, "proyecto": {e.jig.ID.String()}}
	expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, "Máquina conectada")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	token := out["refresh_token"].(string)

	e.sql(t, `UPDATE oauth_grants SET created_at = now() - interval '10 days' WHERE jkt <> ''`)
	e.sql(t, `INSERT INTO org_rules (org_id, max_token_days, tokens_since) VALUES ($1, 7, now() - interval '9 days')`, e.equipo.ID)
	for range 2 {
		got, out = e.refresh(t, m, "jig", token)
		want(t, got, out, 400, "invalid_grant")
		if why, _ := out["error_description"].(string); !strings.Contains(why, "vuelve a iniciar la sesión") {
			t.Fatalf("sin decir qué hacer: %v", out)
		}
	}

	e.sql(t, `DELETE FROM org_rules WHERE org_id = $1`, e.equipo.ID)
	if got, out = e.refresh(t, m, "jig", token); got != 200 {
		t.Fatalf("sin el tope: %d %v", got, out)
	}
}

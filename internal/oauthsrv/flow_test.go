package oauthsrv_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

const (
	redirect = "https://app.example.com/callback"
	verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	remote   = "203.0.113.7:4444"
)

func challengeOf(v string) string {
	h := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

type env struct {
	t     *testing.T
	ctx   context.Context
	pool  *pgxpool.Pool
	q     *store.Queries
	az    *authz.Authorizer
	svc   *oauthsrv.Service
	tok   *tokens.Service
	token http.Handler
	org   store.Organization
	proj  store.Project
	ana   store.User // dueña de la organización
	beto  store.User // colaborador
	cora  store.User // lectora
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	az := authz.New(q)
	e := &env{t: t, ctx: ctx, pool: pool, q: q, az: az}
	e.svc = oauthsrv.New(pool, az, "https://hub.example.com")
	e.tok = tokens.New(pool, az)
	e.tok.OAuth = e.svc
	e.token = e.svc.TokenRoute(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.ana, e.beto, e.cora = mk("ana"), mk("beto"), mk("cora")
	var err error
	if e.org, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	for u, role := range map[uuid.UUID]string{e.ana.ID: "owner", e.beto.ID: "contributor", e.cora.ID: "reader"} {
		if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: u, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	if e.proj, err = q.CreateProject(ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: "tablero", Name: "Tablero", JigdProject: "tablero", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	for u, role := range map[uuid.UUID]string{e.ana.ID: "owner", e.beto.ID: "contributor", e.cora.ID: "reader"} {
		u := u
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.proj.ID, UserID: &u, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e *env) caller(u store.User) accounts.Caller {
	return accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.7"}
}

// newApp crea una aplicación de la persona con los alcances dados.
func (e *env) newApp(owner store.User, confidential bool, scopes ...string) (store.OauthApp, string) {
	e.t.Helper()
	app, raw, err := e.svc.CreateApp(e.ctx, e.caller(owner), oauthsrv.Owner{UserID: owner.ID}, oauthsrv.AppInput{
		Name: "Panel de revisión", RedirectURIs: []string{redirect}, Scopes: scopes, Confidential: confidential})
	if err != nil {
		e.t.Fatalf("CreateApp: %v", err)
	}
	return app, raw
}

// code autoriza la aplicación como esa persona y devuelve el código de autorización.
func (e *env) code(app store.OauthApp, user store.User, scope string, sel oauthsrv.Selection) string {
	e.t.Helper()
	az, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: scope, State: "estado-1",
		CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"})
	if f != nil {
		e.t.Fatalf("ParseAuthRequest: %v", f)
	}
	to, err := e.svc.Approve(e.ctx, e.caller(user), *az, sel)
	if err != nil {
		e.t.Fatalf("Approve: %v", err)
	}
	u, err := url.Parse(to)
	if err != nil || !strings.HasPrefix(to, redirect+"?") || u.Query().Get("state") != "estado-1" || u.Query().Get("iss") != "https://hub.example.com" {
		e.t.Fatalf("redirección inesperada: %q", to)
	}
	return u.Query().Get("code")
}

// post llama a un manejador con un formulario; basic, si viene, son client_id y secreto por Authorization: Basic.
func (e *env) post(h http.Handler, form url.Values, basic ...string) (int, map[string]any) {
	e.t.Helper()
	req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = remote
	if len(basic) == 2 {
		req.SetBasicAuth(url.QueryEscape(basic[0]), url.QueryEscape(basic[1]))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (e *env) exchange(app store.OauthApp, code string, extra ...string) (int, map[string]any) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier}}
	if !app.Confidential {
		form.Set("client_id", app.ClientID)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		form.Set(extra[i], extra[i+1])
	}
	return e.post(e.token, form)
}

func (e *env) refresh(app store.OauthApp, refresh string) (int, map[string]any) {
	return e.post(e.token, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {app.ClientID}})
}

// pair autoriza y canjea. Un cliente confidencial se identifica en auth ("client_id", id, "client_secret", secreto).
func (e *env) pair(app store.OauthApp, user store.User, scope string, sel oauthsrv.Selection, auth ...string) (access, refresh string) {
	e.t.Helper()
	status, body := e.exchange(app, e.code(app, user, scope, sel), auth...)
	if status != 200 {
		e.t.Fatalf("canje: %d %v", status, body)
	}
	access, _ = body["access_token"].(string)
	refresh, _ = body["refresh_token"].(string)
	if !strings.HasPrefix(access, "jh_oat_") || len(access) != len("jh_oat_")+40 || !strings.HasPrefix(refresh, "jh_ort_") || len(refresh) != len("jh_ort_")+40 {
		e.t.Fatalf("formato de los tokens: %q %q", access, refresh)
	}
	return access, refresh
}

func (e *env) valid(access string) bool {
	_, err := e.tok.Authenticate(e.ctx, access, "203.0.113.7")
	return err == nil
}

func (e *env) can(access string, act authz.Action, res authz.Resource) bool {
	pr, err := e.tok.Authenticate(e.ctx, access, "203.0.113.7")
	if err != nil {
		e.t.Fatalf("Authenticate: %v", err)
	}
	return e.az.Can(e.ctx, pr.Actor, act, res)
}

func wantErr(t *testing.T, status int, body map[string]any, wantStatus int, wantCode string) {
	t.Helper()
	if status != wantStatus || body["error"] != wantCode {
		t.Errorf("respuesta %d %v, se esperaba %d %s", status, body, wantStatus, wantCode)
	}
}

func TestFullFlowPublicClient(t *testing.T) {
	e := newEnv(t)
	app, raw := e.newApp(e.beto, false, "project.read", "project.comment", "user.read")
	if raw != "" || app.Confidential || len(app.SecretHash) != 0 {
		t.Fatal("una aplicación pública no tiene secreto")
	}
	status, body := e.exchange(app, e.code(app, e.beto, "project.read user.read", oauthsrv.Selection{All: true}))
	if status != 200 || body["token_type"] != "Bearer" || body["expires_in"] != float64(3600) || body["scope"] != "project.read user.read" {
		t.Fatalf("respuesta del canje: %d %v", status, body)
	}
	access := body["access_token"].(string)
	pr, err := e.tok.Authenticate(e.ctx, access, "203.0.113.7")
	if err != nil {
		t.Fatalf("/api/v1 debe aceptar el token: %v", err)
	}
	if pr.Actor.ID != e.beto.ID || pr.Actor.Token == nil || pr.Token.Name != "Panel de revisión" {
		t.Errorf("principal: %+v", pr)
	}
	res := authz.ProjectRes(e.proj)
	if !e.az.Can(e.ctx, pr.Actor, authz.ProjectRead, res) {
		t.Error("el token debe poder leer lo que beto puede leer")
	}
	if e.az.Can(e.ctx, pr.Actor, authz.ProjectComment, res) {
		t.Error("no se pidió project.comment en esta autorización: no debe poder comentar")
	}
	// los tokens personales siguen valiendo y un token OAuth inventado no
	if _, err := e.tok.Authenticate(e.ctx, "jh_oat_"+strings.Repeat("x", 40), "203.0.113.7"); err == nil {
		t.Error("un jh_oat_ desconocido no debe valer")
	}
	// se guardó solo el hash (SHA-256): ni el token ni su prefijo están en la base
	var total, clear int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*), count(*) FILTER (WHERE octet_length(token_hash) <> 32 OR position(convert_to('jh_o', 'UTF8') in token_hash) > 0) FROM oauth_tokens`).Scan(&total, &clear); err != nil || total == 0 || clear != 0 {
		t.Errorf("los tokens no pueden estar en claro: %d de %d %v", clear, total, err)
	}
}

func TestFullFlowConfidentialClientBasicAndPost(t *testing.T) {
	e := newEnv(t)
	app, secret := e.newApp(e.beto, true, "project.read")
	if !strings.HasPrefix(secret, "jh_ocs_") || len(secret) != len("jh_ocs_")+40 || strings.Contains(string(app.SecretHash), "jh_ocs_") {
		t.Fatalf("secreto de cliente: %q", secret)
	}
	form := func() url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "code": {e.code(app, e.beto, "project.read", oauthsrv.Selection{All: true})}, "redirect_uri": {redirect}, "code_verifier": {verifier}}
	}
	if status, body := e.post(e.token, form(), app.ClientID, secret); status != 200 || body["access_token"] == nil {
		t.Errorf("client_secret_basic: %d %v", status, body)
	}
	f := form()
	f.Set("client_id", app.ClientID)
	f.Set("client_secret", secret)
	if status, body := e.post(e.token, f); status != 200 || body["access_token"] == nil {
		t.Errorf("client_secret_post: %d %v", status, body)
	}
	wantStatusAndCode := func(status int, body map[string]any, s int, c string) { t.Helper(); wantErr(t, status, body, s, c) }
	status, body := e.post(e.token, form(), app.ClientID, "jh_ocs_"+strings.Repeat("a", 40))
	wantStatusAndCode(status, body, 401, "invalid_client")
	status, body = e.post(e.token, form())
	wantStatusAndCode(status, body, 401, "invalid_client")
	// recién rotado valen el nuevo y el viejo; rotando otra vez, el viejo deja de servir
	_, newSecret, err := e.svc.RotateSecret(e.ctx, e.caller(e.beto), app.ID)
	if err != nil || newSecret == secret {
		t.Fatalf("RotateSecret: %v", err)
	}
	for _, s := range []string{secret, newSecret} {
		if status, body := e.post(e.token, form(), app.ClientID, s); status != 200 {
			t.Errorf("recién rotado: %d %v", status, body)
		}
	}
	if _, _, err := e.svc.RotateSecret(e.ctx, e.caller(e.beto), app.ID); err != nil {
		t.Fatalf("RotateSecret: %v", err)
	}
	status, body = e.post(e.token, form(), app.ClientID, secret)
	wantStatusAndCode(status, body, 401, "invalid_client")
}

func TestClientSecretFailuresAreLimited(t *testing.T) {
	e := newEnv(t)
	app, secret := e.newApp(e.beto, true, "project.read")
	for i := 0; i < 10; i++ {
		e.post(e.token, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"jh_ort_x"}}, app.ClientID, "jh_ocs_"+strings.Repeat("b", 40))
	}
	status, body := e.post(e.token, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"jh_ort_x"}}, app.ClientID, secret)
	wantErr(t, status, body, 429, "invalid_client")
}

func TestPKCEIsMandatoryAndChecked(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	req := oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: "project.read", State: "s"}
	for name, mut := range map[string]func(*oauthsrv.AuthRequest){
		"sin challenge": func(r *oauthsrv.AuthRequest) {},
		"plain":         func(r *oauthsrv.AuthRequest) { r.CodeChallenge, r.CodeChallengeMethod = verifier, "plain" },
		"sin método":    func(r *oauthsrv.AuthRequest) { r.CodeChallenge = challengeOf(verifier) },
		"implícito": func(r *oauthsrv.AuthRequest) {
			r.ResponseType, r.CodeChallenge, r.CodeChallengeMethod = "token", challengeOf(verifier), "S256"
		},
		"sin state": func(r *oauthsrv.AuthRequest) {
			r.State, r.CodeChallenge, r.CodeChallengeMethod = "", challengeOf(verifier), "S256"
		},
	} {
		r := req
		mut(&r)
		if _, f := e.svc.ParseAuthRequest(e.ctx, r); f == nil || f.ToPage {
			t.Errorf("%s: debe fallar redirigiendo el error a la aplicación: %+v", name, f)
		}
	}
	// verifier incorrecto: invalid_grant y el código queda quemado
	code := e.code(app, e.beto, "project.read", oauthsrv.Selection{All: true})
	status, body := e.exchange(app, code, "code_verifier", strings.Repeat("a", 50))
	wantErr(t, status, body, 400, "invalid_grant")
	status, body = e.exchange(app, code)
	wantErr(t, status, body, 400, "invalid_grant")
	// sin verifier
	status, body = e.exchange(app, e.code(app, e.beto, "project.read", oauthsrv.Selection{All: true}), "code_verifier", "")
	wantErr(t, status, body, 400, "invalid_grant")
}

func TestRedirectURIMustMatchExactly(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	for _, bad := range []string{"https://app.example.com/callback/", "https://app.example.com/callback?x=1", "https://evil.example.com/callback", "http://app.example.com/callback", "https://app.example.com"} {
		_, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: bad, State: "s", CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"})
		if f == nil || !f.ToPage {
			t.Errorf("%q: una dirección distinta nunca se redirige, se muestra una página: %+v", bad, f)
		}
	}
	if _, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: "jhc_noexiste", RedirectURI: redirect, State: "s"}); f == nil || !f.ToPage {
		t.Error("un cliente desconocido se muestra como página")
	}
	// en el canje, otro redirect_uri que el de la autorización
	code := e.code(app, e.beto, "project.read", oauthsrv.Selection{All: true})
	status, body := e.exchange(app, code, "redirect_uri", "https://app.example.com/otro")
	wantErr(t, status, body, 400, "invalid_grant")
}

func TestScopeMustBeRegisteredAndGrantable(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	_, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: "project.read project.land", State: "s",
		CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"})
	if f == nil || f.Code != "invalid_scope" || f.ToPage {
		t.Errorf("pedir más de lo registrado: %+v", f)
	}
	if _, f = e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: "org.settings", State: "s",
		CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"}); f == nil || f.Code != "invalid_scope" {
		t.Errorf("un permiso que no va en un token: %+v", f)
	}
	if _, _, err := e.svc.CreateApp(e.ctx, e.caller(e.beto), oauthsrv.Owner{UserID: e.beto.ID}, oauthsrv.AppInput{Name: "x", RedirectURIs: []string{redirect}, Scopes: []string{"org.settings"}}); err == nil {
		t.Error("una aplicación no puede registrar un permiso que no va en un token")
	}
	// sin scope: solo lectura
	az, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, State: "s", CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"})
	if f != nil || len(az.Scopes) != 1 || az.Scopes[0] != "project.read" {
		t.Errorf("alcance por defecto: %+v %v", az, f)
	}
}

func TestResourceIndicator(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	base := oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, State: "s", CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"}
	ok := base
	ok.Resources = []string{"https://hub.example.com/api/v1"}
	if az, f := e.svc.ParseAuthRequest(e.ctx, ok); f != nil || az.Resource != "https://hub.example.com/api/v1" {
		t.Errorf("la API es un recurso válido: %+v %v", az, f)
	}
	bad := base
	bad.Resources = []string{"https://otro.example.com/mcp"}
	if _, f := e.svc.ParseAuthRequest(e.ctx, bad); f == nil || f.Code != "invalid_target" {
		t.Errorf("otro recurso: %+v", f)
	}
}

func TestAuthorizationCodeIsSingleUseAndReuseRevokesTheFamily(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	code := e.code(app, e.beto, "project.read", oauthsrv.Selection{All: true})
	status, body := e.exchange(app, code)
	if status != 200 {
		t.Fatalf("primer canje: %d %v", status, body)
	}
	access, refresh := body["access_token"].(string), body["refresh_token"].(string)
	if !e.valid(access) {
		t.Fatal("el token recién emitido debe valer")
	}
	status, body = e.exchange(app, code)
	wantErr(t, status, body, 400, "invalid_grant")
	if e.valid(access) {
		t.Error("reusar el código debe revocar lo que salió de él")
	}
	status, body = e.refresh(app, refresh)
	wantErr(t, status, body, 400, "invalid_grant")
	var n int
	_ = e.pool.QueryRow(e.ctx, `SELECT count(*) FROM audit_events WHERE action = $1`, audit.OAuthTokenReuse).Scan(&n)
	if n == 0 {
		t.Error("la reutilización debe quedar en la auditoría")
	}
}

func TestCodeExpires(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	code := e.code(app, e.beto, "project.read", oauthsrv.Selection{All: true})
	if _, err := e.pool.Exec(e.ctx, `UPDATE oauth_codes SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	status, body := e.exchange(app, code)
	wantErr(t, status, body, 400, "invalid_grant")
}

func TestCodeOfAnotherClientIsRejected(t *testing.T) {
	e := newEnv(t)
	a, _ := e.newApp(e.beto, false, "project.read")
	b, _ := e.newApp(e.beto, false, "project.read")
	code := e.code(a, e.beto, "project.read", oauthsrv.Selection{All: true})
	status, body := e.exchange(b, code)
	wantErr(t, status, body, 400, "invalid_grant")
	status, body = e.exchange(a, code)
	wantErr(t, status, body, 400, "invalid_grant") // quemado por el intento ajeno
}

func TestRefreshRotatesAndReuseRevokesTheFamily(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read", "project.comment")
	access1, refresh1 := e.pair(app, e.beto, "project.read project.comment", oauthsrv.Selection{All: true})
	status, body := e.refresh(app, refresh1)
	if status != 200 {
		t.Fatalf("refresco: %d %v", status, body)
	}
	access2, refresh2 := body["access_token"].(string), body["refresh_token"].(string)
	if access2 == access1 || refresh2 == refresh1 || !e.valid(access2) {
		t.Fatal("el refresco emite un par nuevo")
	}
	// el refresco viejo ya se usó: presentarlo otra vez es un robo
	status, body = e.refresh(app, refresh1)
	wantErr(t, status, body, 400, "invalid_grant")
	if e.valid(access2) {
		t.Error("tras la reutilización se revoca la familia, también el token de acceso vigente")
	}
	status, body = e.refresh(app, refresh2)
	wantErr(t, status, body, 400, "invalid_grant")
}

func TestRefreshCanNarrowButNeverWiden(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read", "project.comment", "project.land")
	_, refresh := e.pair(app, e.beto, "project.read project.comment", oauthsrv.Selection{All: true})
	status, body := e.post(e.token, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {app.ClientID}, "scope": {"project.read project.land"}})
	wantErr(t, status, body, 400, "invalid_scope")
	status, body = e.post(e.token, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {app.ClientID}, "scope": {"project.read"}})
	if status != 200 || body["scope"] != "project.read" {
		t.Fatalf("pedir menos vale: %d %v", status, body)
	}
	access := body["access_token"].(string)
	if !e.can(access, authz.ProjectRead, authz.ProjectRes(e.proj)) || e.can(access, authz.ProjectComment, authz.ProjectRes(e.proj)) {
		t.Error("el token de acceso refrescado lleva solo lo pedido")
	}
}

func TestRefreshExpiredOrOfAnotherClient(t *testing.T) {
	e := newEnv(t)
	a, _ := e.newApp(e.beto, false, "project.read")
	b, _ := e.newApp(e.beto, false, "project.read")
	_, refresh := e.pair(a, e.beto, "project.read", oauthsrv.Selection{All: true})
	status, body := e.refresh(b, refresh)
	wantErr(t, status, body, 400, "invalid_grant")
	if _, err := e.pool.Exec(e.ctx, `UPDATE oauth_tokens SET expires_at = now() - interval '1 minute' WHERE kind = 'refresh'`); err != nil {
		t.Fatal(err)
	}
	status, body = e.refresh(a, refresh)
	wantErr(t, status, body, 400, "invalid_grant")
}

func TestAccessTokenExpiresInAnHour(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	access, _ := e.pair(app, e.beto, "project.read", oauthsrv.Selection{All: true})
	var secs float64
	if err := e.pool.QueryRow(e.ctx, `SELECT extract(epoch FROM expires_at - created_at) FROM oauth_tokens WHERE kind = 'access'`).Scan(&secs); err != nil || secs < 3599 || secs > 3601 {
		t.Errorf("el token de acceso dura 1 h: %v %v", secs, err)
	}
	if err := e.pool.QueryRow(e.ctx, `SELECT extract(epoch FROM expires_at - created_at) / 86400 FROM oauth_tokens WHERE kind = 'refresh'`).Scan(&secs); err != nil || secs < 29.99 || secs > 30.01 {
		t.Errorf("el de refresco dura 30 días: %v %v", secs, err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE oauth_tokens SET expires_at = now() - interval '1 second' WHERE kind = 'access'`); err != nil {
		t.Fatal(err)
	}
	if e.valid(access) {
		t.Error("un token de acceso vencido no vale")
	}
}

func TestRevocationRFC7009(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	other, _ := e.newApp(e.beto, false, "project.read")
	revoke := http.HandlerFunc(e.svc.HandleRevoke)
	access, refresh := e.pair(app, e.beto, "project.read", oauthsrv.Selection{All: true})

	// otra aplicación no puede revocarlo (y no se entera de si existe)
	if status, _ := e.post(revoke, url.Values{"token": {access}, "client_id": {other.ClientID}}); status != 200 || !e.valid(access) {
		t.Errorf("una aplicación ajena no revoca: %d, vigente=%v", status, e.valid(access))
	}
	// revocar el de acceso deja el de refresco
	if status, _ := e.post(revoke, url.Values{"token": {access}, "client_id": {app.ClientID}}); status != 200 || e.valid(access) {
		t.Errorf("revocar el token de acceso: %d, vigente=%v", status, e.valid(access))
	}
	status, body := e.refresh(app, refresh)
	if status != 200 {
		t.Fatalf("el refresco sigue valiendo: %d %v", status, body)
	}
	access2, refresh2 := body["access_token"].(string), body["refresh_token"].(string)
	// revocar el de refresco anula toda la autorización
	if status, _ := e.post(revoke, url.Values{"token": {refresh2}, "client_id": {app.ClientID}}); status != 200 {
		t.Fatalf("revocar el refresco: %d", status)
	}
	if e.valid(access2) {
		t.Error("revocar el refresco revoca la familia")
	}
	if status, body := e.refresh(app, refresh2); status != 400 {
		t.Errorf("el refresco revocado no vale: %d %v", status, body)
	}
	// un token desconocido responde 200 igual
	if status, _ := e.post(revoke, url.Values{"token": {"jh_oat_" + strings.Repeat("z", 40)}, "client_id": {app.ClientID}}); status != 200 {
		t.Errorf("desconocido: %d", status)
	}
	var n int
	_ = e.pool.QueryRow(e.ctx, `SELECT count(*) FROM audit_events WHERE action = $1`, audit.OAuthTokenRevoked).Scan(&n)
	if n == 0 {
		t.Error("la revocación debe quedar en la auditoría")
	}
}

func TestPersonRevokesGrantFromSettings(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	access, refresh := e.pair(app, e.beto, "project.read", oauthsrv.Selection{All: true})
	rows, err := e.svc.GrantsOf(e.ctx, e.caller(e.beto))
	if err != nil || len(rows) != 1 || rows[0].AppName != "Panel de revisión" {
		t.Fatalf("GrantsOf: %v %v", rows, err)
	}
	if rows2, _ := e.svc.GrantsOf(e.ctx, e.caller(e.cora)); len(rows2) != 0 {
		t.Error("cada persona ve solo sus autorizaciones")
	}
	if err := e.svc.RevokeGrant(e.ctx, e.caller(e.cora), rows[0].ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("otra persona no retira mi autorización: %v", err)
	}
	if err := e.svc.RevokeGrant(e.ctx, e.caller(e.beto), rows[0].ID); err != nil {
		t.Fatal(err)
	}
	if e.valid(access) {
		t.Error("retirar la autorización corta el token de acceso al instante")
	}
	if status, _ := e.refresh(app, refresh); status != 400 {
		t.Error("y el de refresco")
	}
	if rows, _ = e.svc.GrantsOf(e.ctx, e.caller(e.beto)); len(rows) != 0 {
		t.Error("ya no aparece")
	}
}

func TestTokenNeverExceedsItsHolder(t *testing.T) {
	e := newEnv(t)
	// la aplicación puede pedir project.approve y project.land, pero cora es lectora y beto no es mantenedor
	app, _ := e.newApp(e.beto, false, "project.read", "project.land", "project.approve", "project.settings")
	res := authz.ProjectRes(e.proj)
	cora, _ := e.pair(app, e.cora, "project.read project.land project.approve", oauthsrv.Selection{All: true})
	if !e.can(cora, authz.ProjectRead, res) {
		t.Error("cora lee")
	}
	if e.can(cora, authz.ProjectLand, res) || e.can(cora, authz.ProjectApprove, res) {
		t.Error("cora es lectora: el token no puede entrar cambios ni aprobar aunque el alcance lo incluya")
	}
	beto, _ := e.pair(app, e.beto, "project.read project.land project.approve", oauthsrv.Selection{All: true})
	if !e.can(beto, authz.ProjectLand, res) {
		t.Error("beto es colaborador: puede entrar cambios")
	}
	if e.can(beto, authz.ProjectApprove, res) {
		t.Error("beto no es mantenedor: el token no aprueba")
	}
	if e.can(beto, authz.ProjectSettings, res) {
		t.Error("project.settings no se pidió en esta autorización")
	}
	// lo que gestiona a las personas nunca va en un token
	if e.can(beto, authz.ProjectAccess, res) || e.can(beto, authz.OrgSettings, authz.OrgRes(e.org.ID)) {
		t.Error("los permisos que deciden permisos no van en un token")
	}
	// quitar un permiso a la aplicación lo quita de lo ya autorizado
	if _, err := e.svc.UpdateApp(e.ctx, e.caller(e.beto), app.ID, oauthsrv.AppInput{Name: app.Name, RedirectURIs: app.RedirectUris, Scopes: []string{"project.read"}}); err != nil {
		t.Fatal(err)
	}
	if e.can(beto, authz.ProjectLand, res) {
		t.Error("la aplicación ya no tiene project.land: el token tampoco")
	}
}

func TestSelectionLimitsOrgsAndProjects(t *testing.T) {
	e := newEnv(t)
	other, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	otherProj, err := e.q.CreateProject(e.ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "x", Name: "X", JigdProject: "x", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(e.ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: e.beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: other.ID, ProjectID: otherProj.ID, UserID: &e.beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	app, _ := e.newApp(e.ana, false, "project.read", "org.read")
	onlyAcme, _ := e.pair(app, e.beto, "project.read org.read", oauthsrv.Selection{OrgIDs: []uuid.UUID{e.org.ID}})
	if !e.can(onlyAcme, authz.ProjectRead, authz.ProjectRes(e.proj)) || !e.can(onlyAcme, authz.OrgRead, authz.OrgRes(e.org.ID)) {
		t.Error("acme está dentro del alcance")
	}
	if e.can(onlyAcme, authz.ProjectRead, authz.ProjectRes(otherProj)) || e.can(onlyAcme, authz.OrgRead, authz.OrgRes(other.ID)) {
		t.Error("la otra organización está fuera del alcance aunque beto sea dueño")
	}
	oneProject, _ := e.pair(app, e.beto, "project.read org.read", oauthsrv.Selection{ProjectIDs: []uuid.UUID{otherProj.ID}})
	if !e.can(oneProject, authz.ProjectRead, authz.ProjectRes(otherProj)) || e.can(oneProject, authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Error("solo el proyecto elegido")
	}
	// ids ajenos o de un proyecto que no ve
	az, _ := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: "project.read", State: "s", CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"})
	if _, err := e.svc.Approve(e.ctx, e.caller(e.cora), *az, oauthsrv.Selection{ProjectIDs: []uuid.UUID{otherProj.ID}}); err == nil {
		t.Error("cora no ve ese proyecto: no puede dar acceso a él")
	}
	if _, err := e.svc.Approve(e.ctx, e.caller(e.cora), *az, oauthsrv.Selection{OrgIDs: []uuid.UUID{other.ID}}); err == nil {
		t.Error("cora no es de esa organización")
	}
	if _, err := e.svc.Approve(e.ctx, e.caller(e.cora), *az, oauthsrv.Selection{}); err == nil {
		t.Error("«solo lo que elija» sin elegir nada es un error, no «todo»")
	}
}

func TestOrgThatRequiresApprovalBlocksUnapprovedApps(t *testing.T) {
	e := newEnv(t)
	owner := e.caller(e.ana)
	if err := e.svc.SetRequireApproval(e.ctx, e.caller(e.beto), e.org.ID, true); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("solo un dueño cambia la política: %v", err)
	}
	if err := e.svc.SetRequireApproval(e.ctx, owner, e.org.ID, true); err != nil {
		t.Fatal(err)
	}
	third, _ := e.newApp(e.cora, false, "project.read")
	res := authz.ProjectRes(e.proj)

	az, _ := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: third.ClientID, RedirectURI: redirect, Scope: "project.read", State: "s", CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"})
	if _, err := e.svc.Approve(e.ctx, e.caller(e.beto), *az, oauthsrv.Selection{OrgIDs: []uuid.UUID{e.org.ID}}); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("elegir una organización que no aprobó la aplicación: %v", err)
	}
	choices, err := e.svc.OrgChoices(e.ctx, authz.ActorOf(e.beto), third)
	if err != nil || len(choices) != 1 || !choices[0].Blocked {
		t.Errorf("la pantalla de consentimiento marca la organización como bloqueada: %+v %v", choices, err)
	}
	// «todo» se concede, pero en la organización que exige aprobación no vale
	access, _ := e.pair(third, e.beto, "project.read", oauthsrv.Selection{All: true})
	if e.can(access, authz.ProjectRead, res) {
		t.Error("una app de terceros no aprobada no toca lo de la organización")
	}
	// un dueño la aprueba
	if err := e.svc.ApproveForOrg(e.ctx, e.caller(e.beto), e.org.ID, third.ClientID); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("solo un dueño aprueba: %v", err)
	}
	if err := e.svc.ApproveForOrg(e.ctx, owner, e.org.ID, "jhc_noexiste"); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("identificador desconocido: %v", err)
	}
	if err := e.svc.ApproveForOrg(e.ctx, owner, e.org.ID, third.ClientID); err != nil {
		t.Fatal(err)
	}
	if !e.can(access, authz.ProjectRead, res) {
		t.Error("aprobada, el mismo token vale en la organización")
	}
	// quitarla la corta al instante
	if err := e.svc.RemoveApproval(e.ctx, owner, e.org.ID, third.ID); err != nil {
		t.Fatal(err)
	}
	if e.can(access, authz.ProjectRead, res) {
		t.Error("quitada de la lista, deja de valer")
	}
	// la aplicación de la propia organización no necesita aprobación
	own, _, err := e.svc.CreateApp(e.ctx, owner, oauthsrv.Owner{OrgID: e.org.ID}, oauthsrv.AppInput{Name: "Bot de Acme", RedirectURIs: []string{redirect}, Scopes: []string{"project.read"}})
	if err != nil {
		t.Fatal(err)
	}
	ownAccess, _ := e.pair(own, e.beto, "project.read", oauthsrv.Selection{OrgIDs: []uuid.UUID{e.org.ID}})
	if !e.can(ownAccess, authz.ProjectRead, res) {
		t.Error("las aplicaciones de la organización valen sin aprobación")
	}
	// política apagada: cualquiera vale
	if err := e.svc.SetRequireApproval(e.ctx, owner, e.org.ID, false); err != nil {
		t.Fatal(err)
	}
	if !e.can(access, authz.ProjectRead, res) {
		t.Error("sin la política, la app vuelve a valer")
	}
}

func TestOwnershipOfApps(t *testing.T) {
	e := newEnv(t)
	app, secret := e.newApp(e.beto, true, "project.read")
	in := oauthsrv.AppInput{Name: "Otro nombre", RedirectURIs: []string{redirect}, Scopes: []string{"project.read"}}
	if _, err := e.svc.UpdateApp(e.ctx, e.caller(e.cora), app.ID, in); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("otra persona no edita mi aplicación: %v", err)
	}
	if _, _, err := e.svc.RotateSecret(e.ctx, e.caller(e.ana), app.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("ni siendo dueña de la organización rota un secreto personal: %v", err)
	}
	if err := e.svc.DeleteApp(e.ctx, e.caller(e.cora), app.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("ni borra: %v", err)
	}
	// un token no gestiona aplicaciones
	tokened := e.caller(e.beto)
	tokened.Actor = tokened.Actor.WithToken(authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{authz.ProjectRead: true}})
	if _, _, err := e.svc.CreateApp(e.ctx, tokened, oauthsrv.Owner{UserID: e.beto.ID}, in); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un token no crea aplicaciones: %v", err)
	}
	// las de una organización, solo sus dueños
	if _, _, err := e.svc.CreateApp(e.ctx, e.caller(e.beto), oauthsrv.Owner{OrgID: e.org.ID}, in); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un colaborador no crea aplicaciones de la organización: %v", err)
	}
	orgApp, _, err := e.svc.CreateApp(e.ctx, e.caller(e.ana), oauthsrv.Owner{OrgID: e.org.ID}, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UpdateApp(e.ctx, e.caller(e.beto), orgApp.ID, in); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("un colaborador no edita la aplicación de la organización: %v", err)
	}
	if err := e.svc.DeleteApp(e.ctx, e.caller(e.ana), orgApp.ID); err != nil {
		t.Errorf("la dueña borra: %v", err)
	}
	// al borrar la aplicación se va todo su acceso
	access, _ := e.pair(app, e.beto, "project.read", oauthsrv.Selection{All: true}, "client_id", app.ClientID, "client_secret", secret)
	if !e.valid(access) {
		t.Fatal("el token recién emitido vale")
	}
	if err := e.svc.DeleteApp(e.ctx, e.caller(e.beto), app.ID); err != nil {
		t.Fatal(err)
	}
	if e.valid(access) {
		t.Error("borrar la aplicación revoca sus tokens")
	}
}

func TestIntrospection(t *testing.T) {
	e := newEnv(t)
	app, secret := e.newApp(e.beto, true, "project.read")
	pub, _ := e.newApp(e.beto, false, "project.read")
	intro := http.HandlerFunc(e.svc.HandleIntrospect)
	access, refresh := e.pair(pub, e.beto, "project.read", oauthsrv.Selection{All: true})
	// una aplicación pública no introspecciona
	status, body := e.post(intro, url.Values{"token": {access}, "client_id": {pub.ClientID}})
	wantErr(t, status, body, 401, "invalid_client")
	// la confidencial solo ve los tokens propios
	status, body = e.post(intro, url.Values{"token": {access}}, app.ClientID, secret)
	if status != 200 || body["active"] != false {
		t.Errorf("token de otra aplicación: %d %v", status, body)
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {e.code(app, e.beto, "project.read", oauthsrv.Selection{All: true})}, "redirect_uri": {redirect}, "code_verifier": {verifier}}
	_, tb := e.post(e.token, form, app.ClientID, secret)
	own := tb["access_token"].(string)
	status, body = e.post(intro, url.Values{"token": {own}}, app.ClientID, secret)
	if status != 200 || body["active"] != true || body["username"] != "beto" || body["client_id"] != app.ClientID || body["scope"] != "project.read" || body["aud"] != "https://hub.example.com/api/v1" {
		t.Errorf("introspección: %d %v", status, body)
	}
	if body["exp"] == nil || strings.Contains(strings.ToLower(toJSON(body)), "jh_o") {
		t.Errorf("sin secretos en la respuesta: %v", body)
	}
	_ = refresh
	status, body = e.post(intro, url.Values{"token": {"jh_oat_" + strings.Repeat("q", 40)}}, app.ClientID, secret)
	if status != 200 || body["active"] != false {
		t.Errorf("token desconocido: %d %v", status, body)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestDynamicRegistration(t *testing.T) {
	e := newEnv(t)
	open, closed := true, false
	e.svc.DynamicForced = &open
	post := func(body string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "/oauth/register", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		e.svc.HandleRegister(rec, req)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	status, body := post(`{"client_name":"Cliente MCP","redirect_uris":["http://127.0.0.1:33418/callback"],"grant_types":["authorization_code","refresh_token"],"response_types":["code"],"token_endpoint_auth_method":"none","scope":"project.read project.land mcp:tools"}`)
	if status != 201 || body["token_endpoint_auth_method"] != "none" || !strings.HasPrefix(body["client_id"].(string), "jhc_") || body["client_secret"] != nil {
		t.Fatalf("registro: %d %v", status, body)
	}
	if body["scope"] != "project.read" {
		t.Errorf("un cliente dinámico no puede pedir project.land ni alcances desconocidos: %v", body["scope"])
	}
	app, err := e.q.GetOAuthAppByClientID(e.ctx, body["client_id"].(string))
	if err != nil || !app.Dynamic || app.Confidential || app.OwnerUserID != nil || app.OwnerOrgID != nil {
		t.Fatalf("la aplicación dinámica es pública y sin dueño: %+v %v", app, err)
	}
	// puerto distinto en la dirección de retorno del propio equipo
	if _, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: "http://127.0.0.1:50000/callback", State: "s",
		CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"}); f != nil {
		t.Errorf("RFC 8252: el puerto del equipo local puede variar: %v", f)
	}
	for name, bad := range map[string]string{
		"redirect http remoto": `{"client_name":"x","redirect_uris":["http://evil.example.com/cb"]}`,
		"sin redirect":         `{"client_name":"x"}`,
		"confidencial":         `{"client_name":"x","redirect_uris":["https://a.example.com/cb"],"token_endpoint_auth_method":"client_secret_basic"}`,
		"implícito":            `{"client_name":"x","redirect_uris":["https://a.example.com/cb"],"response_types":["token"]}`,
		"password":             `{"client_name":"x","redirect_uris":["https://a.example.com/cb"],"grant_types":["password"]}`,
		"sin nombre":           `{"redirect_uris":["https://a.example.com/cb"]}`,
		"comodín":              `{"client_name":"x","redirect_uris":["https://*.example.com/cb"]}`,
	} {
		if status, _ := post(bad); status != 400 {
			t.Errorf("%s: debe rechazarse (400), dio %d", name, status)
		}
	}
	// tope por dirección y hora
	e.svc.DynamicPerHour = 3
	var last int
	for i := 0; i < 4; i++ {
		last, _ = post(`{"client_name":"otro","redirect_uris":["https://a.example.com/cb"]}`)
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("tope por IP: %d", last)
	}
	// tope total y registro cerrado
	e.svc.DynamicPerHour, e.svc.DynamicMax = 1000, 1
	if status, _ := post(`{"client_name":"otro","redirect_uris":["https://a.example.com/cb"]}`); status != http.StatusServiceUnavailable {
		t.Errorf("tope total: %d", status)
	}
	e.svc.DynamicForced = &closed
	if status, _ := post(`{"client_name":"otro","redirect_uris":["https://a.example.com/cb"]}`); status != http.StatusForbidden {
		t.Errorf("registro cerrado: %d", status)
	}
}

func TestDynamicRegistrationIsClosedUntilAnAdminOpensIt(t *testing.T) {
	e := newEnv(t)
	post := func() (int, string) {
		req := httptest.NewRequest("POST", "/oauth/register", strings.NewReader(`{"client_name":"Cliente MCP","redirect_uris":["https://a.example.com/cb"]}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		e.svc.HandleRegister(rec, req)
		return rec.Code, rec.Body.String()
	}
	if status, body := post(); status != http.StatusForbidden || !strings.Contains(body, "https://hub.example.com/ajustes/desarrollador/aplicaciones") {
		t.Fatalf("de fábrica está cerrado y dice cómo darse de alta a mano: %d %s", status, body)
	}
	if err := e.q.SetInstanceSetting(e.ctx, store.SetInstanceSettingParams{Key: accounts.SettingOAuthRegistration, Value: "true"}); err != nil {
		t.Fatal(err)
	}
	if status, body := post(); status != http.StatusCreated {
		t.Fatalf("abierto desde la administración: %d %s", status, body)
	}
	closed := false
	e.svc.DynamicForced = &closed
	if status, _ := post(); status != http.StatusForbidden {
		t.Fatalf("la variable de entorno manda sobre el interruptor: %d", status)
	}
}

func TestDynamicClientUnusedIsPruned(t *testing.T) {
	e := newEnv(t)
	if _, err := e.q.CreateOAuthApp(e.ctx, store.CreateOAuthAppParams{ClientID: "jhc_viejo", Name: "Viejo", Dynamic: true, RedirectUris: []string{redirect}, Scopes: []string{"project.read"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE oauth_apps SET created_at = now() - interval '31 days'`); err != nil {
		t.Fatal(err)
	}
	if err := e.q.PruneDynamicOAuthApps(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.GetOAuthAppByClientID(e.ctx, "jhc_viejo"); err == nil {
		t.Error("un cliente dinámico que nadie autorizó en 30 días se borra")
	}
}

func TestAuditNeverHasSecrets(t *testing.T) {
	e := newEnv(t)
	app, secret := e.newApp(e.beto, true, "project.read")
	access, refresh := e.pair(app, e.beto, "project.read", oauthsrv.Selection{All: true}, "client_id", app.ClientID, "client_secret", secret)
	if _, _, err := e.svc.RotateSecret(e.ctx, e.caller(e.beto), app.ID); err != nil {
		t.Fatal(err)
	}
	rows, err := e.pool.Query(e.ctx, `SELECT action, detail::text FROM audit_events WHERE action LIKE 'oauth.%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var action, detail string
		if err := rows.Scan(&action, &detail); err != nil {
			t.Fatal(err)
		}
		seen[action] = true
		for _, s := range []string{secret, access, refresh, "jh_oat_", "jh_ort_", "jh_oac_", "jh_ocs_"} {
			if strings.Contains(detail, s) {
				t.Errorf("%s lleva un secreto en el detalle: %s", action, detail)
			}
		}
	}
	for _, want := range []string{audit.OAuthAppCreated, audit.OAuthGrantCreated, audit.OAuthAppSecretRotated} {
		if !seen[want] {
			t.Errorf("falta el evento %s", want)
		}
	}
}

func TestAgentsCannotAuthorizeNorUseOAuth(t *testing.T) {
	e := newEnv(t)
	agent, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "claude-ana", DisplayName: "claude-ana"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET kind = 'agent', responsible_user_id = $1 WHERE id = $2`, e.ana.ID, agent.ID); err != nil {
		t.Fatal(err)
	}
	agent, _ = e.q.GetUser(e.ctx, agent.ID)
	app, _ := e.newApp(e.ana, false, "project.read")
	az, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: "project.read", State: "s", CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"})
	if f != nil {
		t.Fatal(f)
	}
	if _, err := e.svc.Approve(e.ctx, e.caller(agent), *az, oauthsrv.Selection{All: true}); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un agente no consiente: %v", err)
	}
}

func TestOtherGrantTypesGoToTheNextHandler(t *testing.T) {
	e := newEnv(t)
	status, _ := e.post(e.token, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:token-exchange"}, "subject_token": {"jh_pat_x"}})
	if status != http.StatusTeapot {
		t.Errorf("el intercambio de tokens sigue en su manejador: %d", status)
	}
	status, body := e.post(e.token, url.Values{"grant_type": {"password"}, "username": {"beto"}, "password": {"x"}})
	if status != http.StatusTeapot {
		t.Errorf("password no lo atiende este servidor: %d %v", status, body)
	}
}

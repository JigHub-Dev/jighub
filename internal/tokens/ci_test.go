package tokens_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/sso"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Identidad de CI: un emisor OIDC falso (httptest, con su descubrimiento y su JWKS propio) firma tokens ES256 y se prueba el
// intercambio de punta a punta contra Postgres. Se corren de noche (necesitan JIGHUB_TEST_DATABASE_URL).

const (
	ciAud = "https://hub.example.com"
	ciSub = "repo:acme/app:ref:refs/heads/main"
)

// fakeIdP es un emisor OIDC mínimo: descubrimiento, JWKS y firma ES256.
type fakeIdP struct {
	srv *httptest.Server
	key *ecdsa.PrivateKey
	kid string
}

func newIdP(t *testing.T) *fakeIdP {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	i := &fakeIdP{key: k, kid: "k1"}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": i.srv.URL, "jwks_uri": i.srv.URL + "/jwks", "authorization_endpoint": i.srv.URL + "/auth",
			"token_endpoint": i.srv.URL + "/token", "response_types_supported": []string{"id_token"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"ES256"}})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{"kty": "EC", "crv": "P-256", "kid": i.kid, "use": "sig", "alg": "ES256",
			"x": b64.EncodeToString(i.key.PublicKey.X.FillBytes(make([]byte, 32))), "y": b64.EncodeToString(i.key.PublicKey.Y.FillBytes(make([]byte, 32)))}}})
	})
	i.srv = httptest.NewServer(mux)
	t.Cleanup(i.srv.Close)
	return i
}

func (i *fakeIdP) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	return signES256(t, i.key, i.kid, claims)
}

func signES256(t *testing.T, key *ecdsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(map[string]string{"alg": "ES256", "typ": "JWT", "kid": kid})
	p, _ := json.Marshal(claims)
	in := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	sum := sha256.Sum256([]byte(in))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return in + "." + b64.EncodeToString(sig)
}

type ciEnv struct {
	*xenv
	idp *fakeIdP
	cli *sso.Client
}

func newCIEnv(t *testing.T) *ciEnv {
	t.Helper()
	x := newXEnv(t)
	c := &ciEnv{xenv: x, idp: newIdP(t), cli: sso.NewClient(true)} // true: el emisor de prueba es http en 127.0.0.1
	x.ex.CI = c.cli
	x.acc.SSO = &accounts.SSODeps{MasterKey: make([]byte, 32), Client: c.cli, DNS: sso.SystemResolver()}
	ctx := context.Background()
	// Ana mantiene el proyecto cerrado y su agente puede entrar cambios en él.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(x.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: x.org.ID, ProjectID: x.priv.ID, UserID: &x.person.ID, Role: "maintainer"}))
	must(x.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: x.org.ID, ProjectID: x.priv.ID, UserID: &x.agent.ID, Role: "contributor"}))
	return c
}

func (c *ciEnv) target() accounts.CITarget { return accounts.CITarget{Org: c.org, Project: &c.priv} }

func (c *ciEnv) input() accounts.CIPolicyInput {
	return accounts.CIPolicyInput{Name: "Despliegue desde main", IssuerKey: "custom", IssuerURL: c.idp.srv.URL, Audience: ciAud, Subject: ciSub,
		AgentHandle: c.agent.Handle, Permissions: []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectChecks}}
}

func (c *ciEnv) policy(t *testing.T, mut func(*accounts.CIPolicyInput)) store.TrustPolicy {
	t.Helper()
	in := c.input()
	if mut != nil {
		mut(&in)
	}
	p, err := c.acc.CreateCITrust(context.Background(), c.caller(c.person), c.target(), in)
	if err != nil {
		t.Fatalf("crear la política: %v", err)
	}
	return p
}

// tok firma un token de CI válido; mut lo estropea.
func (c *ciEnv) tok(t *testing.T, mut func(map[string]any)) string {
	t.Helper()
	now := time.Now()
	m := map[string]any{"iss": c.idp.srv.URL, "sub": ciSub, "aud": ciAud, "exp": now.Add(5 * time.Minute).Unix(), "iat": now.Unix(), "nbf": now.Unix(),
		"jti": uuid.NewString(), "repository": "acme/app"}
	if mut != nil {
		mut(m)
	}
	return c.idp.sign(t, m)
}

func (c *ciEnv) swap(raw string, mut func(*tokens.ExchangeRequest)) (tokens.ExchangeResponse, *tokens.OAuthError) {
	r := tokens.ExchangeRequest{GrantType: tokens.GrantTokenExchange, SubjectToken: raw, SubjectTokenType: tokens.TypeJWT, Audience: aud, Org: c.org.Slug, Project: c.priv.Slug, IP: "198.51.100.8"}
	if mut != nil {
		mut(&r)
	}
	return c.ex.Exchange(context.Background(), r)
}

func (c *ciEnv) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := c.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCIIntercambioFeliz(t *testing.T) {
	c := newCIEnv(t)
	pol := c.policy(t, nil)
	raw := c.tok(t, nil)
	resp, oe := c.swap(raw, nil)
	if oe != nil {
		t.Fatalf("el intercambio debería funcionar: %v", oe)
	}
	cl := c.verify(t, resp.AccessToken)
	if cl.Sub != "claude-ana" || cl.Kind != "agent" || cl.Human != "ana" || cl.Responsible != "user:"+c.person.ID.String() || cl.ResponsibleKind != "person" {
		t.Errorf("identidad del token: %+v", cl)
	}
	// Alcance: lo que la política concede (leer, entrar cambios; «checks» no tiene alcance en jigd) y solo en el proyecto de la política.
	if cl.Scope != "project:cerrado:land project:cerrado:read" {
		t.Errorf("alcance: %q", cl.Scope)
	}
	if strings.Contains(cl.Scope, "all:") {
		t.Error("la identidad de CI nunca lleva all:")
	}
	if cl.ClientID != "ci:"+pol.ID.String() || cl.Exp-cl.Iat != 300 || resp.ExpiresIn != 300 {
		t.Errorf("client_id %q, vida %d s, expires_in %d", cl.ClientID, cl.Exp-cl.Iat, resp.ExpiresIn)
	}
	if c.count(t, "SELECT count(*) FROM trust_token_uses WHERE org_id = $1", c.org.ID) != 1 {
		t.Error("el jti debe quedar anotado")
	}
	if c.count(t, "SELECT count(*) FROM trust_policies WHERE id = $1 AND last_used_at IS NOT NULL", pol.ID) != 1 {
		t.Error("la política anota su último uso")
	}
	// Auditoría: la política que casó, el sujeto y nunca el token.
	var detail string
	if err := c.pool.QueryRow(context.Background(), "SELECT detail::text FROM audit_events WHERE action = 'ci.exchange' AND result = 'ok' AND org_id = $1", c.org.ID).Scan(&detail); err != nil {
		t.Fatalf("falta el evento ci.exchange: %v", err)
	}
	if !strings.Contains(detail, "Despliegue desde main") || !strings.Contains(detail, ciSub) {
		t.Errorf("el evento debe decir la política y el sujeto: %s", detail)
	}
	if strings.Contains(detail, raw) || strings.Contains(detail, resp.AccessToken) || strings.Contains(detail, strings.Split(raw, ".")[2]) {
		t.Error("el evento no puede llevar ningún token")
	}
}

func TestCIRechazosSinFiltrarLaPolitica(t *testing.T) {
	c := newCIEnv(t)
	c.policy(t, nil)
	other := newIdP(t) // un emisor sin políticas
	wrongKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	cases := []struct {
		name string
		raw  string
	}{
		{"audiencia mala", c.tok(t, func(m map[string]any) { m["aud"] = "https://otro.example.com" })},
		{"sub de otra rama", c.tok(t, func(m map[string]any) { m["sub"] = "repo:acme/app:ref:refs/heads/dev" })},
		{"sub vacío", c.tok(t, func(m map[string]any) { delete(m, "sub") })},
		{"emisor sin políticas", other.sign(t, map[string]any{"iss": other.srv.URL, "sub": ciSub, "aud": ciAud, "exp": now.Add(time.Minute).Unix(), "jti": "x"})},
		{"iss que miente (clave del emisor falso)", signES256(t, wrongKey, "k1", map[string]any{"iss": c.idp.srv.URL, "sub": ciSub, "aud": ciAud, "exp": now.Add(time.Minute).Unix(), "jti": "y"})},
		{"firma de otra clave y otro kid", signES256(t, wrongKey, "otro", map[string]any{"iss": c.idp.srv.URL, "sub": ciSub, "aud": ciAud, "exp": now.Add(time.Minute).Unix(), "jti": "z"})},
		{"vencido", c.tok(t, func(m map[string]any) {
			m["exp"] = now.Add(-10 * time.Minute).Unix()
			m["iat"] = now.Add(-20 * time.Minute).Unix()
		})},
		{"aún no vale", c.tok(t, func(m map[string]any) { m["nbf"] = now.Add(10 * time.Minute).Unix() })},
		{"emitido en el futuro", c.tok(t, func(m map[string]any) { m["iat"] = now.Add(10 * time.Minute).Unix() })},
		{"sin exp", c.tok(t, func(m map[string]any) { delete(m, "exp") })},
		{"vive días", c.tok(t, func(m map[string]any) { m["exp"] = now.Add(72 * time.Hour).Unix() })},
		{"sin jti", c.tok(t, func(m map[string]any) { delete(m, "jti") })},
		{"no es un JWT", "esto-no-es-un-jwt"},
		{"JWT sin firma (alg none)", b64.EncodeToString([]byte(`{"alg":"none"}`)) + "." + b64.EncodeToString([]byte(`{"iss":"`+c.idp.srv.URL+`","sub":"`+ciSub+`","aud":"`+ciAud+`","exp":9999999999,"jti":"n"}`)) + "."},
	}
	var first string
	for _, tc := range cases {
		_, oe := c.swap(tc.raw, nil)
		if oe == nil || oe.Code != "invalid_grant" || oe.Status != 400 {
			t.Errorf("%s: %v, se esperaba invalid_grant", tc.name, oe)
			continue
		}
		if first == "" {
			first = oe.Desc
		}
		// Todos los rechazos dicen lo mismo: no se filtra qué política hay ni qué condición falló.
		if oe.Desc != first || strings.Contains(oe.Desc, "Despliegue") || strings.Contains(oe.Desc, "repo:") || strings.Contains(oe.Desc, "agente") {
			t.Errorf("%s: la explicación filtra detalles: %q", tc.name, oe.Desc)
		}
	}
	if c.count(t, "SELECT count(*) FROM trust_token_uses") != 0 {
		t.Error("un rechazo no gasta jti")
	}
	// Los rechazos iguales se agrupan: cada motivo distinto deja su línea, sin pasar de uno por intento.
	if n := c.count(t, "SELECT count(*) FROM audit_events WHERE action = 'ci.exchange' AND result = 'denied'"); n < 1 || n > len(cases) {
		t.Errorf("rechazos auditados: %d de %d intentos", n, len(cases))
	}
}

func TestCIReplayDelJti(t *testing.T) {
	c := newCIEnv(t)
	c.policy(t, nil)
	raw := c.tok(t, nil)
	if _, oe := c.swap(raw, nil); oe != nil {
		t.Fatal(oe)
	}
	if _, oe := c.swap(raw, nil); oe == nil || oe.Code != "invalid_grant" {
		t.Fatalf("el mismo token no se cambia dos veces: %v", oe)
	}
	// Con carrera: varias peticiones a la vez con un token nuevo, solo una pasa (lo decide la clave primaria, como entre réplicas).
	raw = c.tok(t, nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, oe := c.swap(raw, nil); oe == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Errorf("de 8 peticiones simultáneas con el mismo token pasaron %d", ok)
	}
	// Otro token del mismo trabajo (otro jti) sí vale.
	if _, oe := c.swap(c.tok(t, nil), nil); oe != nil {
		t.Errorf("un jti nuevo vale: %v", oe)
	}
}

func TestCIAlcanceNuncaMayorQueElAgente(t *testing.T) {
	c := newCIEnv(t)
	c.policy(t, nil)
	// Lo pedido tiene que caber en la política y en lo que el agente puede.
	for _, bad := range []string{"project:cerrado:approve", "all:read", "project:abierto:read", "project:cerrado:admin", "nada"} {
		if _, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) { r.Scope = bad }); oe == nil || oe.Code != "invalid_scope" {
			t.Errorf("scope %q debería fallar con invalid_scope: %v", bad, oe)
		}
	}
	resp, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) { r.Scope = "project:cerrado:read" })
	if oe != nil || c.verify(t, resp.AccessToken).Scope != "project:cerrado:read" {
		t.Fatalf("reducir sí se puede: %v %+v", oe, resp)
	}
	// La política da «entrar cambios», pero el agente solo es lector del proyecto: el token no puede más que su titular.
	if err := c.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: c.org.ID, ProjectID: c.priv.ID, UserID: &c.agent.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	resp, oe = c.swap(c.tok(t, nil), nil)
	if oe != nil || c.verify(t, resp.AccessToken).Scope != "project:cerrado:read" {
		t.Fatalf("el agente lector no entra cambios: %v %+v", oe, resp)
	}
	// Sin ningún rol, el agente no puede nada: no hay token vacío.
	if _, err := c.pool.Exec(context.Background(), "DELETE FROM project_roles WHERE user_id = $1", c.agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, oe = c.swap(c.tok(t, nil), nil); oe == nil {
		t.Error("un agente sin acceso no recibe token")
	}
}

func TestCIPoliticaDeOrganizacion(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	// Política de toda la organización: cubre sus proyectos con lo que el agente pueda en cada uno.
	ana := c.caller(c.person)
	if _, err := c.acc.CreateCITrust(ctx, ana, accounts.CITarget{Org: c.org}, c.input()); err == nil {
		t.Fatal("Ana es mantenedora del proyecto, no dueña de la organización: no crea políticas de toda la organización")
	}
	if _, err := c.pool.Exec(ctx, "UPDATE org_members SET role = 'owner' WHERE org_id = $1 AND user_id = $2", c.org.ID, c.person.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.acc.CreateCITrust(ctx, ana, accounts.CITarget{Org: c.org}, c.input()); err == nil {
		t.Fatal("el agente no es de la organización: antes hay que añadirlo")
	}
	if err := c.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: c.org.ID, UserID: c.agent.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.acc.CreateCITrust(ctx, ana, accounts.CITarget{Org: c.org}, c.input()); err != nil {
		t.Fatalf("política de la organización: %v", err)
	}
	// Otra organización donde el mismo agente es contribuidor: la política de esta organización no la cubre.
	otra, err := c.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	ajeno, err := c.q.CreateProject(ctx, store.CreateProjectParams{OrgID: otra.ID, Slug: "ajeno", Name: "Ajeno", JigdProject: "ajeno", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: otra.ID, ProjectID: ajeno.ID, UserID: &c.agent.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	resp, oe := c.swap(c.tok(t, nil), nil)
	if oe != nil {
		t.Fatal(oe)
	}
	// El agente es lector en la organización (proyectos internos) y contribuidor en el cerrado: nada de otra organización.
	if sc := c.verify(t, resp.AccessToken).Scope; sc != "project:abierto:read project:cerrado:land project:cerrado:read" {
		t.Errorf("alcance de la política de organización: %q", sc)
	}
}

func TestCIAgenteYResponsable(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	c.policy(t, nil)
	if _, oe := c.swap(c.tok(t, nil), nil); oe != nil {
		t.Fatal(oe)
	}
	// El responsable se desactiva: un agente de CI siempre responde ante alguien activo.
	if _, err := c.pool.Exec(ctx, "UPDATE users SET disabled_at = now() WHERE id = $1", c.person.ID); err != nil {
		t.Fatal(err)
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe == nil || oe.Code != "invalid_grant" {
		t.Errorf("responsable desactivado: %v", oe)
	}
	if _, err := c.pool.Exec(ctx, "UPDATE users SET disabled_at = NULL WHERE id = $1", c.person.ID); err != nil {
		t.Fatal(err)
	}
	// El propio agente desactivado.
	if _, err := c.pool.Exec(ctx, "UPDATE users SET disabled_at = now() WHERE id = $1", c.agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe == nil || oe.Code != "invalid_grant" {
		t.Errorf("agente desactivado: %v", oe)
	}
}

func TestCIPausadaBorradaYAmbigua(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	ana := c.caller(c.person)
	pol := c.policy(t, nil)
	if err := c.acc.SetCITrustEnabled(ctx, ana, c.target(), pol.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe == nil || oe.Code != "invalid_grant" {
		t.Errorf("una política pausada no casa: %v", oe)
	}
	if err := c.acc.SetCITrustEnabled(ctx, ana, c.target(), pol.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe != nil {
		t.Errorf("reactivada: %v", oe)
	}
	// Dos políticas que casan con el mismo token: se rechaza (hacen falta políticas que no se solapen).
	c.policy(t, func(in *accounts.CIPolicyInput) { in.Name = "Otra" })
	if _, oe := c.swap(c.tok(t, nil), nil); oe == nil || oe.Code != "invalid_grant" {
		t.Errorf("ambigua: %v", oe)
	}
	// Borrar una deja la otra funcionando.
	if err := c.acc.DeleteCITrust(ctx, ana, c.target(), pol.ID); err != nil {
		t.Fatal(err)
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe != nil {
		t.Errorf("con una sola política vuelve a valer: %v", oe)
	}
	for _, a := range []string{"ci.trust.created", "ci.trust.updated", "ci.trust.deleted"} {
		if c.count(t, "SELECT count(*) FROM audit_events WHERE action = $1 AND org_id = $2", a, c.org.ID) == 0 {
			t.Errorf("falta el evento %s", a)
		}
	}
}

func TestCICreacionReglas(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	ana := c.caller(c.person)
	bad := func(name string, mut func(*accounts.CIPolicyInput)) {
		t.Helper()
		in := c.input()
		mut(&in)
		in.Name = name
		if _, err := c.acc.CreateCITrust(ctx, ana, c.target(), in); err == nil {
			t.Errorf("%s: debería rechazarse", name)
		} else {
			kind(t, err, accounts.KindInvalid, name)
		}
	}
	// Comodines peligrosos.
	for _, sub := range []string{"*", "repo:*", "re*", "repo:acme*", "repo:*/app", "repo:acme/*/x", "repo:acme/**", " ", ""} {
		sub := sub
		bad("sub "+sub, func(in *accounts.CIPolicyInput) { in.Subject = sub })
	}
	bad("extra con * suelto", func(in *accounts.CIPolicyInput) { in.Extra = "environment = *" })
	bad("claim reservado", func(in *accounts.CIPolicyInput) { in.Extra = "aud = x" })
	bad("extra mal escrito", func(in *accounts.CIPolicyInput) { in.Extra = "environment" })
	// GitHub: el prefijo del sub fija al menos el dueño.
	bad("github sin dueño", func(in *accounts.CIPolicyInput) { in.IssuerKey, in.Subject = "github", "sub:acme/*" })
	// Permisos que una política no puede dar.
	bad("approve", func(in *accounts.CIPolicyInput) { in.Permissions = []authz.Action{authz.ProjectApprove} })
	bad("settings", func(in *accounts.CIPolicyInput) {
		in.Permissions = []authz.Action{authz.ProjectRead, authz.ProjectSettings}
	})
	bad("crear proyectos", func(in *accounts.CIPolicyInput) { in.Permissions = []authz.Action{authz.OrgProjectCreate} })
	bad("sin permisos", func(in *accounts.CIPolicyInput) { in.Permissions = nil })
	// Duración.
	bad("más de 5 min", func(in *accounts.CIPolicyInput) { in.TTLSeconds = 900 })
	bad("menos de 1 min", func(in *accounts.CIPolicyInput) { in.TTLSeconds = 10 })
	// Emisor.
	bad("emisor sin elegir", func(in *accounts.CIPolicyInput) { in.IssuerKey = "" })
	bad("emisor sin descubrimiento", func(in *accounts.CIPolicyInput) { in.IssuerURL = c.idp.srv.URL + "/nada" })
	// Agente: una persona no es un agente; el agente de otra persona no se presta; sin acceso al proyecto no sirve.
	bad("una persona", func(in *accounts.CIPolicyInput) { in.AgentHandle = c.other.Handle })
	bad("agente inexistente", func(in *accounts.CIPolicyInput) { in.AgentHandle = "no-existe" })
	theirs, err := c.acc.CreateAgent(ctx, c.caller(c.other), accounts.AgentInput{Handle: "claude-beto"})
	if err != nil {
		t.Fatal(err)
	}
	bad("agente de otra persona", func(in *accounts.CIPolicyInput) { in.AgentHandle = theirs.Handle })
	mine, err := c.acc.CreateAgent(ctx, ana, accounts.AgentInput{Handle: "claude-ana-2"})
	if err != nil {
		t.Fatal(err)
	}
	bad("agente sin acceso al proyecto", func(in *accounts.CIPolicyInput) { in.AgentHandle = mine.Handle })
	// Quién crea: solo una persona con sesión y con ajustes del proyecto.
	if _, err := c.acc.CreateCITrust(ctx, c.caller(c.other), c.target(), c.input()); err == nil {
		t.Error("Beto no ajusta el proyecto")
	} else {
		kind(t, err, accounts.KindForbidden, "sin permiso de ajustes")
	}
	agentActor := accounts.Caller{Actor: authz.ActorOf(c.agent), IP: "203.0.113.5"}
	if _, err := c.acc.CreateCITrust(ctx, agentActor, c.target(), c.input()); err == nil {
		t.Error("un agente no crea políticas")
	}
	withToken := accounts.Caller{Actor: authz.ActorOf(c.person).WithToken(authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{authz.ProjectSettings: true}}), IP: "203.0.113.5"}
	if _, err := c.acc.CreateCITrust(ctx, withToken, c.target(), c.input()); err == nil {
		t.Error("un token no crea políticas: solo la sesión de una persona")
	}
	// Lo bueno sí, y no se repite el nombre.
	c.policy(t, func(in *accounts.CIPolicyInput) { in.Subject = "repo:acme/*\n" + ciSub })
	if _, err := c.acc.CreateCITrust(ctx, ana, c.target(), c.input()); err == nil {
		t.Error("el nombre no se repite")
	} else {
		kind(t, err, accounts.KindConflict, "nombre repetido")
	}
}

func TestCIEmisorSSRF(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	c.acc.SSO.Client = sso.NewClient(false) // como en producción: solo https y nunca una red privada
	for _, iss := range []string{"https://127.0.0.1", "https://10.0.0.5/oidc", "https://169.254.169.254", "https://localhost", "https://intranet.internal", "http://example.com", "https://user:pw@example.com", "https://example.com/?x=1"} {
		in := c.input()
		in.IssuerURL = iss
		if _, err := c.acc.CreateCITrust(ctx, c.caller(c.person), c.target(), in); err == nil {
			t.Errorf("el emisor %q debería rechazarse", iss)
		}
	}
	// Una política que ya estuviera guardada con una dirección privada tampoco hace llamar al servidor: el intercambio falla antes de salir.
	bogus := "https://127.0.0.1:9"
	cond, _ := json.Marshal(map[string][]string{"sub": {ciSub}})
	if _, err := c.q.CreateTrustPolicy(ctx, store.CreateTrustPolicyParams{OrgID: c.org.ID, ProjectID: &c.priv.ID, Name: "interna", Issuer: bogus, Audience: ciAud, Conditions: cond,
		AgentID: c.agent.ID, Permissions: []string{"project.read"}, TtlSeconds: 300}); err != nil {
		t.Fatal(err)
	}
	c.ex.CI = sso.NewClient(false)
	raw := signES256(t, c.idp.key, "k1", map[string]any{"iss": bogus, "sub": ciSub, "aud": ciAud, "exp": time.Now().Add(time.Minute).Unix(), "jti": "ssrf"})
	start := time.Now()
	if _, oe := c.swap(raw, nil); oe == nil || oe.Code != "invalid_grant" {
		t.Errorf("emisor en red privada: %v", oe)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("el rechazo por SSRF debe ser inmediato, sin intentar conectar")
	}
}

func TestCIProbarNoGastaNiGuarda(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	c.policy(t, nil)
	res, err := c.acc.CITest(ctx, c.caller(c.person), c.target(), "Bearer "+c.tok(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !res.SignedOK || res.Matches != 1 || len(res.Policies) != 1 || !res.Policies[0].Match {
		t.Errorf("la prueba debería casar con una política: %+v", res)
	}
	// Un token de otro sujeto no casa y la prueba dice qué claim falló, sin repetir su valor.
	res, err = c.acc.CITest(ctx, c.caller(c.person), c.target(), c.tok(t, func(m map[string]any) { m["sub"] = "repo:acme/otro:ref:refs/heads/main" }))
	if err != nil || res.Matches != 0 || len(res.Policies[0].Reasons) == 0 || strings.Contains(strings.Join(res.Policies[0].Reasons, " "), "otro") {
		t.Errorf("sub distinto: %+v %v", res, err)
	}
	// Un token vencido se acepta en la prueba y se avisa; uno con la firma mala sale «sin verificar» y no casa.
	res, err = c.acc.CITest(ctx, c.caller(c.person), c.target(), c.tok(t, func(m map[string]any) { m["exp"] = time.Now().Add(-time.Hour).Unix() }))
	if err != nil || !res.Expired || !res.SignedOK {
		t.Errorf("vencido: %+v %v", res, err)
	}
	wrong, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	res, err = c.acc.CITest(ctx, c.caller(c.person), c.target(), signES256(t, wrong, "k1", map[string]any{"iss": c.idp.srv.URL, "sub": ciSub, "aud": ciAud, "exp": time.Now().Add(time.Minute).Unix(), "jti": "j"}))
	if err != nil || res.SignedOK || res.Matches != 0 {
		t.Errorf("firma mala: %+v %v", res, err)
	}
	if _, err := c.acc.CITest(ctx, c.caller(c.person), c.target(), "basura"); err == nil {
		t.Error("lo que no es un JWT se rechaza")
	}
	if _, err := c.acc.CITest(ctx, c.caller(c.other), c.target(), c.tok(t, nil)); err == nil {
		t.Error("sin permiso de ajustes no se prueba")
	}
	if c.count(t, "SELECT count(*) FROM trust_token_uses") != 0 {
		t.Error("probar no gasta el jti")
	}
	var detail string
	if err := c.pool.QueryRow(ctx, "SELECT string_agg(detail::text, ' ') FROM audit_events WHERE action = 'ci.trust.tested'").Scan(&detail); err != nil || detail == "" {
		t.Fatalf("la prueba se audita: %v", err)
	}
	if strings.Contains(detail, ciSub) || strings.Contains(detail, "eyJ") {
		t.Errorf("la auditoría de la prueba no lleva el token: %s", detail)
	}
}

func TestCIPorHTTP(t *testing.T) {
	c := newCIEnv(t)
	c.policy(t, nil)
	srv := httptest.NewServer(http.HandlerFunc(c.ex.HandleToken))
	defer srv.Close()
	post := func(raw string) (*http.Response, map[string]any) {
		form := url.Values{"grant_type": {tokens.GrantTokenExchange}, "subject_token_type": {tokens.TypeJWT}, "subject_token": {raw}, "audience": {aud}, "jighub_org": {c.org.Slug}, "jighub_project": {c.priv.Slug}}
		resp, err := http.Post(srv.URL, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}
	resp, out := post(c.tok(t, nil))
	if resp.StatusCode != 200 || out["access_token"] == nil || resp.Header.Get("Cache-Control") != "no-store" || out["token_type"] != "Bearer" {
		t.Fatalf("respuesta: %d %v", resp.StatusCode, out)
	}
	resp, out = post(c.tok(t, func(m map[string]any) { m["aud"] = "otra" }))
	if resp.StatusCode != 400 || out["error"] != "invalid_grant" {
		t.Errorf("rechazo: %d %v", resp.StatusCode, out)
	}
	// El descubrimiento anuncia el tipo JWT solo cuando el intercambio de CI está activo.
	rec := httptest.NewRecorder()
	c.ex.HandleMetadata(rec, httptest.NewRequest("GET", "/.well-known/oauth-authorization-server", nil))
	if !strings.Contains(rec.Body.String(), tokens.TypeJWT) {
		t.Errorf("los metadatos deben anunciar %s: %s", tokens.TypeJWT, rec.Body.String())
	}
	c.ex.CI = nil
	if _, oe := c.swap(c.tok(t, nil), nil); oe == nil || oe.Code != "invalid_request" {
		t.Errorf("sin verificador de CI, el tipo JWT no existe: %v", oe)
	}
}

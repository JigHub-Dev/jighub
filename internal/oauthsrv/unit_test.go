package oauthsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateRedirectURI(t *testing.T) {
	good := []string{
		"https://app.example.com/callback", "https://app.example.com/cb?x=1", "http://127.0.0.1/cb", "http://127.0.0.1:8123/cb", "http://localhost:3000/cb",
		"http://[::1]:9000/cb", "com.ejemplo.app:/retorno", "cursor.app://cb",
	}
	for _, u := range good {
		if err := ValidateRedirectURI(u); err != nil {
			t.Errorf("%q debería valer: %v", u, err)
		}
	}
	bad := []string{
		"", "http://example.com/cb", "https://", "https://app.example.com/cb#frag", "https://*.example.com/cb", "javascript:alert(1)", "data:text/html,x",
		"file:///etc/passwd", "app:/cb", "https://user:pass@example.com/cb", "/relativa", "ftp://example.com/x", "https://exa\nmple.com/cb",
		"https://example.com/" + strings.Repeat("a", 400),
	}
	for _, u := range bad {
		if err := ValidateRedirectURI(u); err == nil {
			t.Errorf("%q no debería valer", u)
		}
	}
}

func TestRedirectMatchesIsExactExceptLoopbackPort(t *testing.T) {
	reg := []string{"https://app.example.com/cb", "http://127.0.0.1/cb", "com.ejemplo.app:/retorno"}
	yes := []string{"https://app.example.com/cb", "http://127.0.0.1/cb", "http://127.0.0.1:5555/cb", "com.ejemplo.app:/retorno"}
	no := []string{
		"https://app.example.com/cb/", "https://app.example.com/cb?x=1", "https://app.example.com:8443/cb", "https://evil.example.com/cb", "http://app.example.com/cb",
		"http://127.0.0.1:5555/otra", "http://localhost:5555/cb", "http://127.0.0.1:5555/cb?x=1", "com.ejemplo.app:/otro", "",
	}
	for _, u := range yes {
		if !redirectMatches(reg, u) {
			t.Errorf("%q debería coincidir", u)
		}
	}
	for _, u := range no {
		if redirectMatches(reg, u) {
			t.Errorf("%q no debería coincidir", u)
		}
	}
}

func TestPKCE(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk" // RFC 7636 apéndice B
	challenge := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if !pkceOK(verifier, challenge) {
		t.Fatal("el ejemplo del RFC 7636 debe verificar")
	}
	for _, v := range []string{"", "corto", verifier + "x", strings.Repeat("a", 129), verifier[:42] + "!"} {
		if pkceOK(v, challenge) {
			t.Errorf("verifier %q no debería valer", v)
		}
	}
	if pkceOK(verifier, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cX") {
		t.Error("un challenge distinto no debe verificar")
	}
}

func TestParseScopes(t *testing.T) {
	got, ok := ParseScopes("project.read  user.read project.read")
	if !ok || len(got) != 2 || got[0] != "project.read" || got[1] != "user.read" {
		t.Fatalf("ParseScopes = %v %v", got, ok)
	}
	for _, bad := range []string{"org.settings", "project.read admin", "project.access", "token.manage"} {
		if _, ok := ParseScopes(bad); ok {
			t.Errorf("%q no puede ir en un token", bad)
		}
	}
	if got, ok := ParseScopes(""); !ok || len(got) != 0 {
		t.Errorf("vacío debe ser válido y vacío: %v %v", got, ok)
	}
}

func TestDynamicScopesAreASubsetOfLowRisk(t *testing.T) {
	for _, a := range dynamicScopes {
		if scopeText[a].Risk {
			t.Errorf("%s es de riesgo y no puede pedirlo un cliente sin dueño", a)
		}
	}
	for _, a := range defaultScopes {
		found := false
		for _, d := range dynamicScopes {
			found = found || a == d
		}
		if !found {
			t.Errorf("el alcance por defecto %s debe poder pedirlo un cliente dinámico", a)
		}
	}
}

func TestFailLimiter(t *testing.T) {
	l := newFailLimiter(3, time.Minute)
	now := time.Now()
	for i := 0; i < 3; i++ {
		if l.blocked("c|1", now) {
			t.Fatalf("bloqueado antes de tiempo, fallo %d", i)
		}
		l.fail("c|1", now)
	}
	if !l.blocked("c|1", now) {
		t.Fatal("debería estar bloqueado tras 3 fallos")
	}
	if l.blocked("c|2", now) {
		t.Fatal("otra dirección no comparte el contador")
	}
	if l.blocked("c|1", now.Add(2*time.Minute)) {
		t.Fatal("pasada la ventana se libera")
	}
}

func TestMergeMetadataKeepsTheExchangerFields(t *testing.T) {
	s := New(nil, nil, "https://hub.example.com/")
	open, closed := true, false
	s.DynamicForced = &open
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=300")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": "https://hub.example.com", "token_endpoint": "https://hub.example.com/oauth/token", "jwks_uri": "https://hub.example.com/.well-known/jwks.json",
			"grant_types_supported": []string{"urn:ietf:params:oauth:grant-type:token-exchange"}, "response_types_supported": []string{},
			"token_endpoint_auth_methods_supported": []string{"none"}, "dpop_signing_alg_values_supported": []string{"EdDSA", "ES256"},
		})
	})
	rec := httptest.NewRecorder()
	s.MergeMetadata(next).ServeHTTP(rec, httptest.NewRequest("GET", "/.well-known/oauth-authorization-server", nil))
	if rec.Code != 200 {
		t.Fatalf("estado %d", rec.Code)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	str := func(k string) string { v, _ := doc[k].(string); return v }
	list := func(k string) []string {
		var out []string
		if l, ok := doc[k].([]any); ok {
			for _, x := range l {
				out = append(out, x.(string))
			}
		}
		return out
	}
	has := func(l []string, v string) bool {
		for _, x := range l {
			if x == v {
				return true
			}
		}
		return false
	}
	if str("authorization_endpoint") != "https://hub.example.com/oauth/authorize" || str("revocation_endpoint") != "https://hub.example.com/oauth/revoke" ||
		str("introspection_endpoint") != "https://hub.example.com/oauth/introspect" || str("registration_endpoint") != "https://hub.example.com/oauth/register" {
		t.Errorf("faltan endpoints: %v", doc)
	}
	if str("jwks_uri") == "" || doc["dpop_signing_alg_values_supported"] == nil {
		t.Error("se perdieron los campos del intercambio de tokens")
	}
	if g := list("grant_types_supported"); !has(g, "authorization_code") || !has(g, "refresh_token") || !has(g, "urn:ietf:params:oauth:grant-type:token-exchange") {
		t.Errorf("grant_types_supported = %v", g)
	}
	if m := list("code_challenge_methods_supported"); len(m) != 1 || m[0] != "S256" {
		t.Errorf("solo S256: %v", m)
	}
	if r := list("response_types_supported"); len(r) != 1 || r[0] != "code" {
		t.Errorf("response_types_supported = %v", r)
	}
	if a := list("token_endpoint_auth_methods_supported"); !has(a, "none") || !has(a, "client_secret_basic") || !has(a, "client_secret_post") {
		t.Errorf("token_endpoint_auth_methods_supported = %v", a)
	}
	if doc["authorization_response_iss_parameter_supported"] != true {
		t.Error("falta authorization_response_iss_parameter_supported")
	}
	if rec.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	s.DynamicForced = &closed
	rec = httptest.NewRecorder()
	s.MergeMetadata(next).ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if strings.Contains(rec.Body.String(), "registration_endpoint") {
		t.Error("sin registro dinámico no se anuncia registration_endpoint")
	}
}

func TestMergeMetadataPassesErrorsThrough(t *testing.T) {
	s := New(nil, nil, "https://hub.example.com")
	rec := httptest.NewRecorder()
	s.MergeMetadata(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", http.StatusServiceUnavailable) })).
		ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("estado %d", rec.Code)
	}
}

func TestResourceMetadata(t *testing.T) {
	s := New(nil, nil, "https://hub.example.com")
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/api/v1"} {
		rec := httptest.NewRecorder()
		s.HandleResourceMetadata(rec, httptest.NewRequest("GET", path, nil))
		var doc map[string]any
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		if doc["resource"] != "https://hub.example.com/api/v1" {
			t.Errorf("%s: resource = %v", path, doc["resource"])
		}
		if as, _ := doc["authorization_servers"].([]any); len(as) != 1 || as[0] != "https://hub.example.com" {
			t.Errorf("%s: authorization_servers = %v", path, doc["authorization_servers"])
		}
	}
	rec := httptest.NewRecorder()
	s.HandleResourceMetadata(rec, httptest.NewRequest("GET", "/.well-known/oauth-protected-resource/otro", nil))
	if rec.Code != 404 {
		t.Errorf("un recurso que no es la API debe dar 404, dio %d", rec.Code)
	}
}

func TestWithResourceMetadataAdds401Hint(t *testing.T) {
	s := New(nil, nil, "https://hub.example.com")
	h := s.WithResourceMetadata(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/user", nil))
	want := `Bearer realm="jighub", resource_metadata="https://hub.example.com/.well-known/oauth-protected-resource/api/v1"`
	if got := rec.Header().Get("WWW-Authenticate"); got != want {
		t.Errorf("WWW-Authenticate = %q", got)
	}
	ok := s.WithResourceMetadata(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("{}")) }))
	rec = httptest.NewRecorder()
	ok.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/user", nil))
	if rec.Code != 200 || rec.Header().Get("WWW-Authenticate") != "" {
		t.Errorf("un 200 no se toca: %d %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
}

func TestAuthorizeRequestWithoutValidClientNeverRedirects(t *testing.T) {
	// Sin base de datos no se puede leer el cliente, pero sí comprobar que falta client_id: error a página, nunca redirección.
	s := New(nil, nil, "https://hub.example.com")
	_, f := s.ParseAuthRequest(t.Context(), AuthRequest{ResponseType: "code", RedirectURI: "https://evil.example.com/cb", State: "x"})
	if f == nil || !f.ToPage {
		t.Fatalf("sin client_id debe mostrar una página: %+v", f)
	}
}

func TestTopesDeOAuthDicenCuantoEsperar(t *testing.T) {
	l := newFailLimiter(2, 5*time.Minute)
	now := time.Now()
	l.fail("c|1", now)
	if d := l.wait("c|1", now); d != 0 {
		t.Fatalf("bajo el tope no se espera: %v", d)
	}
	l.fail("c|1", now.Add(time.Minute))
	if d := l.wait("c|1", now.Add(2*time.Minute)); d != 3*time.Minute {
		t.Fatalf("espera hasta que salga el primer fallo: %v", d)
	}

	s := New(nil, nil, "https://hub.example.com")
	s.Allow = func(string) (string, time.Duration, bool) { return "máximo de 60 por minuto", 40 * time.Second, false }
	w := httptest.NewRecorder()
	if s.allow(w, httptest.NewRequest(http.MethodPost, "/oauth/revoke", nil)) {
		t.Fatal("debía negarse")
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "40" || body["error"] != "slow_down" ||
		body["error_description"] != "máximo de 60 por minuto" {
		t.Fatalf("%d %q %v", w.Code, w.Header().Get("Retry-After"), body)
	}
}

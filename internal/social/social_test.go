package social_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"jighub/internal/social"
)

const redirect = "https://hub.example.com/entrar/x/retorno"

func s256(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// fakeGitHub imita GitHub: comprueba el código, el PKCE y el secreto, y responde la cuenta y sus correos.
func fakeGitHub(t *testing.T, emails string) (*httptest.Server, *string) {
	t.Helper()
	var challenge string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login/oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		challenge = r.URL.Query().Get("code_challenge")
		w.WriteHeader(200)
	})
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("code") != "buen-codigo" || r.PostForm.Get("client_id") != "cid" || r.PostForm.Get("client_secret") != "sec" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"bad_verification_code"}`))
			return
		}
		if s256(r.PostForm.Get("code_verifier")) != challenge {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"pkce"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"gho_prueba","token_type":"bearer","scope":"read:user,user:email"}`))
	})
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer gho_prueba" {
				w.WriteHeader(401)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /user", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id": 4242, "login": "Ana-Dev", "name": "Ana Pérez", "avatar_url": "https://avatars.example/ana.png", "email": "publico@x.com"}`))
	}))
	mux.HandleFunc("GET /user/emails", auth(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(emails)) }))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &challenge
}

func TestGitHub(t *testing.T) {
	ctx := context.Background()
	srv, _ := fakeGitHub(t, `[{"email":"otro@x.com","primary":false,"verified":true},{"email":"Ana@Example.com","primary":true,"verified":true}]`)
	p := social.NewGitHub(social.GitHubConfig{ClientID: "cid", ClientSecret: "sec", AuthURL: srv.URL + "/login/oauth/authorize", TokenURL: srv.URL + "/login/oauth/access_token", APIURL: srv.URL})
	st := social.NewState()
	authURL, err := p.AuthURL(ctx, redirect, st)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if q.Get("state") != st.State || q.Get("client_id") != "cid" || q.Get("redirect_uri") != redirect || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") != s256(st.Verifier) {
		t.Fatalf("dirección de autorización: %v", q)
	}
	if !strings.Contains(q.Get("scope"), "user:email") {
		t.Fatalf("scope: %q", q.Get("scope"))
	}
	// «Visitar» la dirección para que el simulador recuerde el desafío PKCE.
	resp, err := http.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	prof, err := p.Profile(ctx, redirect, "buen-codigo", st)
	if err != nil {
		t.Fatal(err)
	}
	if prof.Provider != "github" || prof.Subject != "4242" || prof.Login != "Ana-Dev" || prof.Name != "Ana Pérez" || prof.Email != "ana@example.com" || !prof.EmailVerified {
		t.Fatalf("perfil: %+v", prof)
	}
	if _, err := p.Profile(ctx, redirect, "otro-codigo", st); err == nil {
		t.Fatal("un código malo debe fallar")
	}
	// Con otro verificador PKCE el servidor rechaza el canje.
	if _, err := p.Profile(ctx, redirect, "buen-codigo", social.NewState()); err == nil {
		t.Fatal("PKCE: otro verificador debe fallar")
	}
}

func TestGitHubSinCorreoVerificado(t *testing.T) {
	srv, _ := fakeGitHub(t, `[{"email":"sin@x.com","primary":true,"verified":false}]`)
	p := social.NewGitHub(social.GitHubConfig{ClientID: "cid", ClientSecret: "sec", AuthURL: srv.URL + "/login/oauth/authorize", TokenURL: srv.URL + "/login/oauth/access_token", APIURL: srv.URL})
	st := social.NewState()
	authURL, _ := p.AuthURL(context.Background(), redirect, st)
	resp, _ := http.Get(authURL)
	resp.Body.Close()
	prof, err := p.Profile(context.Background(), redirect, "buen-codigo", st)
	if err != nil {
		t.Fatal(err)
	}
	if prof.Email != "" || prof.EmailVerified {
		t.Fatalf("un correo sin verificar no se acepta: %+v", prof)
	}
}

// fakeGoogle imita un proveedor OIDC: descubrimiento, JWKS RSA, y un token que firma el id_token con el nonce recibido.
type fakeIdP struct {
	srv       *httptest.Server
	key       *rsa.PrivateKey
	nonce     string
	challenge string
	override  func(claims jwt.MapClaims)
	signWith  *rsa.PrivateKey // si no es nil, firma con otra clave que la publicada en el JWKS
}

func newFakeGoogle(t *testing.T) *fakeIdP {
	t.Helper()
	f := &fakeIdP{}
	f.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/auth", "token_endpoint": f.srv.URL + "/token",
			"jwks_uri": f.srv.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		n := base64.RawURLEncoding.EncodeToString(f.key.N.Bytes())
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig", "n": n, "e": "AQAB"}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("code") != "buen-codigo" || s256(r.PostForm.Get("code_verifier")) != f.challenge {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		claims := jwt.MapClaims{
			"iss": f.srv.URL, "aud": "gid", "sub": "109876543210", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
			"nonce": f.nonce, "email": "Beto@Gmail.com", "email_verified": true, "name": "Beto Ruiz", "picture": "https://lh3.example/b.png",
		}
		if f.override != nil {
			f.override(claims)
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		tok.Header["kid"] = "k1"
		key := f.key
		if f.signWith != nil {
			key = f.signWith
		}
		signed, _ := tok.SignedString(key)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ya29.x", "token_type": "Bearer", "expires_in": 3600, "id_token": signed})
	})
	return f
}

func TestGoogle(t *testing.T) {
	ctx := context.Background()
	f := newFakeGoogle(t)
	p := social.NewGoogle(social.GoogleConfig{ClientID: "gid", ClientSecret: "gsec", Issuer: f.srv.URL})
	st := social.NewState()
	authURL, err := p.AuthURL(ctx, redirect, st)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if q.Get("nonce") != st.Nonce || q.Get("state") != st.State || q.Get("code_challenge") != s256(st.Verifier) || !strings.Contains(q.Get("scope"), "openid") {
		t.Fatalf("autorización OIDC: %v", q)
	}
	f.nonce, f.challenge = st.Nonce, q.Get("code_challenge")
	prof, err := p.Profile(ctx, redirect, "buen-codigo", st)
	if err != nil {
		t.Fatal(err)
	}
	if prof.Provider != "google" || prof.Subject != "109876543210" || prof.Login != "Beto" || prof.Email != "beto@gmail.com" || !prof.EmailVerified || prof.Name != "Beto Ruiz" {
		t.Fatalf("perfil: %+v", prof)
	}
}

func TestGoogleRechaza(t *testing.T) {
	ctx := context.Background()
	for name, mod := range map[string]func(c jwt.MapClaims){
		"nonce ajeno":     func(c jwt.MapClaims) { c["nonce"] = "otro" },
		"audiencia ajena": func(c jwt.MapClaims) { c["aud"] = "otro-cliente" },
		"emisor ajeno":    func(c jwt.MapClaims) { c["iss"] = "https://malo.example.com" },
		"vencido":         func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"firma ajena":     func(c jwt.MapClaims) {},
	} {
		f := newFakeGoogle(t)
		p := social.NewGoogle(social.GoogleConfig{ClientID: "gid", ClientSecret: "gsec", Issuer: f.srv.URL})
		st := social.NewState()
		authURL, err := p.AuthURL(ctx, redirect, st)
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(authURL)
		f.nonce, f.challenge, f.override = st.Nonce, u.Query().Get("code_challenge"), mod
		if name == "firma ajena" {
			f.signWith, _ = rsa.GenerateKey(rand.Reader, 2048)
		}
		if _, err := p.Profile(ctx, redirect, "buen-codigo", st); err == nil {
			t.Errorf("%s: debería rechazarse", name)
		}
	}
	// Descubrimiento imposible: el proveedor falla de forma clara.
	st := social.NewState()
	bad := social.NewGoogle(social.GoogleConfig{ClientID: "gid", ClientSecret: "gsec", Issuer: "http://127.0.0.1:1"})
	if _, err := bad.AuthURL(ctx, redirect, st); err == nil {
		t.Error("sin descubrimiento no hay dirección de autorización")
	}
}

func TestRegistro(t *testing.T) {
	r := social.NewRegistry(social.NewGitHub(social.GitHubConfig{ClientID: "a", ClientSecret: "b"}), social.NewGoogle(social.GoogleConfig{ClientID: "a", ClientSecret: "b"}))
	if _, ok := r.Get("github"); !ok {
		t.Fatal("github registrado")
	}
	if _, ok := r.Get("gitlab"); ok {
		t.Fatal("gitlab no existe")
	}
	var names []string
	for _, p := range r.All() {
		names = append(names, p.Label())
	}
	if strings.Join(names, ",") != "GitHub,Google" {
		t.Fatalf("orden: %v", names)
	}
	var nilReg *social.Registry
	if _, ok := nilReg.Get("github"); ok || len(nilReg.All()) != 0 {
		t.Fatal("un registro nulo no tiene proveedores")
	}
	if got := social.RedirectURL("https://hub.example.com/", "github"); got != "https://hub.example.com/entrar/github/retorno" {
		t.Fatalf("redirect: %s", got)
	}
}

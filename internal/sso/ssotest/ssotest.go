// Package ssotest es un proveedor OIDC falso que corre en el proceso de la prueba (httptest): descubrimiento, claves,
// autorización con PKCE y endpoint de token con un id_token firmado con RS256. Sirve para probar el SSO de punta a punta
// sin red. «Entrar» en el proveedor se hace con Authorize, que hace lo que haría el navegador de la persona.
package ssotest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Provider es el proveedor falso.
type Provider struct {
	Server   *httptest.Server
	ClientID string
	Secret   string

	mu    sync.Mutex
	key   *rsa.PrivateKey
	codes map[string]grant
	// Claims son las afirmaciones que irán en el id_token de la próxima entrada, además de iss, aud, sub, exp, iat y nonce.
	Claims map[string]any
	// Subject es el `sub` del id_token.
	Subject string
	// Tamper cambia el id_token justo antes de firmarlo (para las pruebas de rechazo): recibe las afirmaciones finales.
	Tamper func(c jwt.MapClaims)
	// WrongNonce hace que el id_token lleve otro nonce.
	WrongNonce bool
	// Requests cuenta las llamadas al endpoint de token.
	Requests int
}

type grant struct {
	nonce, challenge, redirect string
	claims                     map[string]any
	subject                    string
}

// New arranca el proveedor. Se apaga solo al terminar la prueba.
func New(t testing.TB) *Provider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{ClientID: "jighub-prueba", Secret: "secreto-de-prueba", key: key, codes: map[string]grant{}, Subject: "sujeto-1",
		Claims: map[string]any{"email": "ana@empresa.test", "email_verified": true, "name": "Ana Prueba"}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /jwks", p.jwks)
	mux.HandleFunc("POST /token", p.token)
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Server.Close)
	return p
}

// Issuer es la dirección del proveedor.
func (p *Provider) Issuer() string { return p.Server.URL }

func (p *Provider) discovery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer": p.Issuer(), "authorization_endpoint": p.Issuer() + "/authorize", "token_endpoint": p.Issuer() + "/token", "jwks_uri": p.Issuer() + "/jwks",
		"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported": []string{"S256"}, "scopes_supported": []string{"openid", "email", "profile"},
	})
}

func (p *Provider) jwks(w http.ResponseWriter, r *http.Request) {
	pub := p.key.PublicKey
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "k1",
		"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

// Authorize hace lo que el navegador de una persona: abre la dirección de autorización que armó jighub, comprueba lo que
// debe llevar (cliente, retorno, PKCE S256, state y nonce) y devuelve la dirección a la que el proveedor la manda de vuelta,
// con el código y el state. Falla la prueba si algo falta.
func (p *Provider) Authorize(t testing.TB, authURL string) string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if got := u.Scheme + "://" + u.Host + u.Path; got != p.Issuer()+"/authorize" {
		t.Fatalf("la dirección de autorización apunta a %s", got) // idioma: no
	}
	switch {
	case q.Get("response_type") != "code":
		t.Fatalf("response_type=%q", q.Get("response_type"))
	case q.Get("client_id") != p.ClientID:
		t.Fatalf("client_id=%q", q.Get("client_id"))
	case q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "":
		t.Fatalf("sin PKCE S256: %v", q) // idioma: no
	case q.Get("state") == "" || q.Get("nonce") == "":
		t.Fatalf("faltan state o nonce: %v", q) // idioma: no
	case q.Get("redirect_uri") == "":
		t.Fatal("falta redirect_uri")
	}
	code := fmt.Sprintf("codigo-%d", time.Now().UnixNano())
	p.mu.Lock()
	claims := map[string]any{}
	for k, v := range p.Claims {
		claims[k] = v
	}
	p.codes[code] = grant{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), claims: claims, subject: p.Subject}
	p.mu.Unlock()
	back, _ := url.Parse(q.Get("redirect_uri"))
	bq := back.Query()
	bq.Set("code", code)
	bq.Set("state", q.Get("state"))
	back.RawQuery = bq.Encode()
	return back.String()
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "form", http.StatusBadRequest)
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	p.mu.Lock()
	p.Requests++
	g, found := p.codes[r.PostForm.Get("code")]
	delete(p.codes, r.PostForm.Get("code")) // un código sirve una sola vez
	tamper, wrong := p.Tamper, p.WrongNonce
	p.mu.Unlock()
	fail := func(msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": msg})
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	switch {
	case id != p.ClientID || secret != p.Secret:
		fail("cliente")
		return
	case !found:
		fail("código desconocido o ya usado") // idioma: no
		return
	case base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge:
		fail("PKCE")
		return
	case r.PostForm.Get("redirect_uri") != g.redirect:
		fail("redirect_uri")
		return
	}
	now := time.Now()
	nonce := g.nonce
	if wrong {
		nonce = "otro-nonce"
	}
	c := jwt.MapClaims{"iss": p.Issuer(), "aud": p.ClientID, "sub": g.subject, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "nonce": nonce}
	for k, v := range g.claims {
		c[k] = v
	}
	if tamper != nil {
		tamper(c)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(p.key)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-" + g.nonce, "token_type": "Bearer", "expires_in": 300, "id_token": signed})
}

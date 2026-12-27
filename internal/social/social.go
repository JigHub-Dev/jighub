// Package social es el inicio de sesión con GitHub (OAuth 2.0) y Google (OpenID Connect) de jighub.
//
// Es solo la parte que habla con el proveedor: arma la dirección de autorización (con `state`, `nonce` y PKCE), cambia el
// código por un perfil verificado y lo entrega como Profile. Quién es el usuario de jighub, la vinculación y las sesiones se
// deciden en internal/web con internal/auth. Las credenciales salen de variables de entorno (config.OAuthApp); sin ellas el
// proveedor no se registra y el botón no aparece.
package social

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"jighub/internal/netguard"
)

// Nombres de los proveedores (los usan las rutas y la columna identities.provider).
const (
	GitHub = "github"
	Google = "google"
)

// Profile es lo que el proveedor afirma de la persona.
type Profile struct {
	Provider      string
	Subject       string // id estable en el proveedor (no el nombre de usuario, que puede cambiar)
	Login         string // nombre de usuario o parte local del correo
	Email         string
	EmailVerified bool
	Name          string
	AvatarURL     string
}

// State son los secretos de una autorización en curso; viven en la ceremonia de la base, no en el navegador.
type State struct {
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"` // PKCE (RFC 7636)
	// Reauth pide al proveedor que la persona se identifique ahora y no se apoye en la sesión que ya tenga con él
	// («confirma que eres tú»). Solo cuenta al armar la dirección: cada proveedor hace lo que su protocolo permita.
	Reauth bool `json:"-"`
}

// NewState genera valores nuevos e impredecibles.
func NewState() State {
	return State{State: random(24), Nonce: random(24), Verifier: oauth2.GenerateVerifier()}
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("sin aleatoriedad del sistema: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Provider es un proveedor de identidad externo.
type Provider interface {
	Name() string
	Label() string
	// AuthURL es adonde se manda al navegador.
	AuthURL(ctx context.Context, redirect string, st State) (string, error)
	// Profile cambia el código por el perfil verificado.
	Profile(ctx context.Context, redirect, code string, st State) (Profile, error)
}

// ErrNotConfigured se devuelve cuando falta el proveedor.
var ErrNotConfigured = errors.New("ese proveedor no está configurado") // idioma: no: registro; la web dice el suyo

// httpClient habla con las direcciones fijas de la instalación (GitHub, Google), no con las que escribe una persona.
var httpClient = &http.Client{Timeout: 15 * time.Second, Transport: cappedTransport()}

func cappedTransport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxResponseHeaderBytes = netguard.MaxResponseHeaderBytes
	return tr
}

func withClient(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, httpClient)
}

// ---- GitHub ----

// GitHubConfig son las credenciales y, para pruebas o GitHub Enterprise, las direcciones del servicio.
type GitHubConfig struct {
	ClientID, ClientSecret string
	AuthURL, TokenURL      string // por defecto github.com
	APIURL                 string // por defecto https://api.github.com
}

type github struct{ c GitHubConfig }

// NewGitHub crea el proveedor de GitHub.
func NewGitHub(c GitHubConfig) Provider {
	if c.AuthURL == "" {
		c.AuthURL = "https://github.com/login/oauth/authorize"
	}
	if c.TokenURL == "" {
		c.TokenURL = "https://github.com/login/oauth/access_token"
	}
	if c.APIURL == "" {
		c.APIURL = "https://api.github.com"
	}
	c.APIURL = strings.TrimRight(c.APIURL, "/")
	return &github{c}
}

func (g *github) Name() string  { return GitHub }
func (g *github) Label() string { return "GitHub" }

func (g *github) conf(redirect string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: g.c.ClientID, ClientSecret: g.c.ClientSecret, RedirectURL: redirect,
		Endpoint: oauth2.Endpoint{AuthURL: g.c.AuthURL, TokenURL: g.c.TokenURL},
		Scopes:   []string{"read:user", "user:email"},
	}
}

func (g *github) AuthURL(_ context.Context, redirect string, st State) (string, error) {
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(st.Verifier)}
	if st.Reauth { // GitHub no sabe exigir la contraseña otra vez: lo más que hace es preguntar con qué cuenta seguir
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "select_account"))
	}
	return g.conf(redirect).AuthCodeURL(st.State, opts...), nil
}

func (g *github) Profile(ctx context.Context, redirect, code string, st State) (Profile, error) {
	ctx = withClient(ctx)
	tok, err := g.conf(redirect).Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return Profile{}, fmt.Errorf("GitHub no aceptó el código: %w", err) // idioma: no: registro; la web dice el suyo
	}
	var u struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
		Email     string `json:"email"`
	}
	if err := g.get(ctx, tok, "/user", &u); err != nil {
		return Profile{}, err
	}
	if u.ID == 0 || u.Login == "" {
		return Profile{}, errors.New("GitHub no devolvió la cuenta") // idioma: no: registro; la web dice el suyo
	}
	p := Profile{Provider: GitHub, Subject: strconv.FormatInt(u.ID, 10), Login: u.Login, Name: u.Name, AvatarURL: u.AvatarURL}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	// Solo se confía en un correo que GitHub marca como verificado; sin permiso para leerlos, la cuenta queda sin correo.
	if err := g.get(ctx, tok, "/user/emails", &emails); err == nil {
		for _, e := range emails {
			if e.Primary && e.Verified {
				p.Email, p.EmailVerified = strings.ToLower(e.Email), true
			}
		}
	}
	if p.Name == "" {
		p.Name = u.Login
	}
	return p, nil
}

func (g *github) get(ctx context.Context, tok *oauth2.Token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.c.APIURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub no responde: %w", err) // idioma: no: registro; la web dice el suyo
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub respondió %d en %s", resp.StatusCode, path) // idioma: no: registro; la web dice el suyo
	}
	return json.Unmarshal(body, out)
}

// ---- Google (OpenID Connect) ----

// GoogleConfig son las credenciales; Issuer es solo para pruebas.
type GoogleConfig struct {
	ClientID, ClientSecret string
	Issuer                 string // por defecto https://accounts.google.com
}

type google struct {
	c  GoogleConfig
	mu sync.Mutex
	op *oidc.Provider
}

// NewGoogle crea el proveedor de Google. El descubrimiento OIDC se hace la primera vez que se usa (y se reintenta si falla).
func NewGoogle(c GoogleConfig) Provider {
	if c.Issuer == "" {
		c.Issuer = "https://accounts.google.com"
	}
	return &google{c: c}
}

func (g *google) Name() string  { return Google }
func (g *google) Label() string { return "Google" }

func (g *google) provider(ctx context.Context) (*oidc.Provider, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.op != nil {
		return g.op, nil
	}
	op, err := oidc.NewProvider(withClient(ctx), g.c.Issuer)
	if err != nil {
		return nil, fmt.Errorf("no pude descubrir la configuración de Google: %w", err) // idioma: no: registro; la web dice el suyo
	}
	g.op = op
	return op, nil
}

func (g *google) conf(op *oidc.Provider, redirect string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: g.c.ClientID, ClientSecret: g.c.ClientSecret, RedirectURL: redirect, Endpoint: op.Endpoint(),
		Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
	}
}

func (g *google) AuthURL(ctx context.Context, redirect string, st State) (string, error) {
	op, err := g.provider(ctx)
	if err != nil {
		return "", err
	}
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(st.Verifier), oidc.Nonce(st.Nonce)}
	if st.Reauth { // Google no admite prompt=login ni max_age: solo pregunta con qué cuenta seguir
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "select_account"))
	}
	return g.conf(op, redirect).AuthCodeURL(st.State, opts...), nil
}

func (g *google) Profile(ctx context.Context, redirect, code string, st State) (Profile, error) {
	op, err := g.provider(ctx)
	if err != nil {
		return Profile{}, err
	}
	ctx = withClient(ctx)
	tok, err := g.conf(op, redirect).Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return Profile{}, fmt.Errorf("Google no aceptó el código: %w", err) // idioma: no: registro; la web dice el suyo
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return Profile{}, errors.New("Google no devolvió el id_token") // idioma: no: registro; la web dice el suyo
	}
	idt, err := op.Verifier(&oidc.Config{ClientID: g.c.ClientID}).Verify(ctx, raw)
	if err != nil {
		return Profile{}, fmt.Errorf("el id_token de Google no es válido: %w", err) // idioma: no: registro; la web dice el suyo
	}
	if idt.Nonce != st.Nonce {
		return Profile{}, errors.New("el id_token de Google no corresponde a esta petición (nonce)") // idioma: no: registro; la web dice el suyo
	}
	var c struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := idt.Claims(&c); err != nil {
		return Profile{}, err
	}
	login := c.Email
	if i := strings.IndexByte(login, '@'); i > 0 {
		login = login[:i]
	}
	p := Profile{Provider: Google, Subject: idt.Subject, Login: login, Name: c.Name, AvatarURL: c.Picture}
	if c.EmailVerified {
		p.Email, p.EmailVerified = strings.ToLower(c.Email), true
	}
	if p.Name == "" {
		p.Name = login
	}
	return p, nil
}

// Registry reúne los proveedores configurados.
type Registry struct {
	byName map[string]Provider
	order  []string
}

// NewRegistry arma el registro con los proveedores que tienen credenciales.
func NewRegistry(ps ...Provider) *Registry {
	r := &Registry{byName: map[string]Provider{}}
	for _, p := range ps {
		r.byName[p.Name()] = p
		r.order = append(r.order, p.Name())
	}
	return r
}

// Get devuelve un proveedor por nombre.
func (r *Registry) Get(name string) (Provider, bool) {
	if r == nil {
		return nil, false
	}
	p, ok := r.byName[name]
	return p, ok
}

// All lista los proveedores en el orden en que se registraron.
func (r *Registry) All() []Provider {
	if r == nil {
		return nil
	}
	out := make([]Provider, 0, len(r.order))
	for _, n := range r.order {
		out = append(out, r.byName[n])
	}
	return out
}

// RedirectURL es la dirección de retorno que se registra en el proveedor.
func RedirectURL(baseURL, provider string) string {
	return strings.TrimRight(baseURL, "/") + "/entrar/" + url.PathEscape(provider) + "/retorno"
}

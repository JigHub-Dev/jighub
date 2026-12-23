// Package sso es la parte de red del inicio de sesión único (SSO) con OIDC por organización: descubrimiento del
// proveedor, dirección de autorización (con `state`, `nonce` y PKCE), cambio del código por un id_token verificado y
// verificación de dominios por registro TXT. No toca la base: quién es la persona en jighub, el alta al primer acceso y
// las sesiones se deciden en internal/auth, y las conexiones en internal/accounts.
//
// El servidor llama a direcciones que escribe una persona de la organización (la del proveedor), así que el cliente HTTP
// se defiende de SSRF: solo https y nunca una red privada, salvo que la instalación lo permita (JIGHUB_SSO_ALLOW_PRIVATE;
// una instalación interna suele tener su proveedor, por ejemplo Keycloak, en la red de la empresa).
package sso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"jighub/internal/netguard"
	"jighub/internal/social"
)

// Config es lo que hace falta para hablar con el proveedor de una conexión.
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// GroupsClaim es el claim de los grupos; vacío, `groups`.
	GroupsClaim string
}

// Claims es lo que el proveedor afirma de la persona, ya verificado el id_token.
type Claims struct {
	Issuer            string
	Subject           string
	Email             string
	EmailVerified     *bool // nil: el proveedor no lo dice (los proveedores de empresa suelen callar)
	Name              string
	PreferredUsername string
	Picture           string
	AMR               []string // métodos con los que la persona se autenticó (RFC 8176)
	AuthTime          time.Time
	Groups            []string // grupos del proveedor (grupos.go): solo para las reglas de la conexión
}

// Discovery resume lo que el proveedor publica en su descubrimiento; la prueba de la conexión lo muestra.
type Discovery struct {
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
	JWKSURL               string
	PKCE                  bool     // admite S256 (o no dice nada: se asume)
	SigningAlgs           []string // los que anuncia
	ScopesOK              bool     // anuncia openid, email y profile (o no dice nada)
}

// signingAlgs son los algoritmos de firma que se aceptan en un id_token. «none» nunca.
var signingAlgs = []string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "PS256", "PS384", "PS512", "EdDSA"}

var scopes = []string{oidc.ScopeOpenID, "email", "profile"}

const providerTTL = 10 * time.Minute

// Client habla con los proveedores. Es seguro usarlo desde varias goroutines.
type Client struct {
	allowPrivate bool
	http         *http.Client

	mu    sync.Mutex
	cache map[string]cachedProvider

	wmu     sync.Mutex // claves de emisores de cargas de trabajo (workload.go)
	wissuer map[string]*workloadIssuer
}

type cachedProvider struct {
	p  *oidc.Provider
	at time.Time
}

// NewClient crea el cliente. allowPrivate admite proveedores en http y en redes privadas (instalaciones internas y pruebas).
func NewClient(allowPrivate bool) *Client {
	return &Client{allowPrivate: allowPrivate, http: newHTTP(allowPrivate), cache: map[string]cachedProvider{}}
}

// ---- cliente HTTP (el común de salida, netguard, que se defiende de SSRF) ----

// maxBody es lo más que se lee de una respuesta del proveedor (descubrimiento, claves, token).
const maxBody = 1 << 20

type limitedTransport struct{ rt http.RoundTripper }

func (t limitedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.rt.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, maxBody), resp.Body}
	return resp, nil
}

func newHTTP(allowPrivate bool) *http.Client {
	c := netguard.NewClient(netguard.Options{AllowPrivate: allowPrivate, Timeout: 15 * time.Second, MaxRedirects: 3})
	c.Transport = limitedTransport{c.Transport}
	return c
}

func (c *Client) ctx(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.http)
	return oidc.ClientContext(ctx, c.http)
}

// CheckIssuer valida la dirección del proveedor antes de guardarla o de llamarla.
func (c *Client) CheckIssuer(raw string) error {
	if len(raw) > 2048 {
		return errors.New("la dirección del proveedor es demasiado larga")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("la dirección del proveedor no es válida")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("la dirección del proveedor (issuer) no lleva parámetros ni fragmento")
	}
	if u.Scheme != "https" && !(c.allowPrivate && u.Scheme == "http") {
		return errors.New("la dirección del proveedor debe empezar por https://")
	}
	if !c.allowPrivate {
		h := strings.ToLower(u.Hostname())
		if ip := net.ParseIP(h); ip != nil && netguard.Internal(ip) {
			return errors.New("esa dirección es de una red privada; esta instalación solo admite proveedores públicos")
		}
		if netguard.LocalName(h) {
			return errors.New("esa dirección es local; esta instalación solo admite proveedores públicos")
		}
	}
	return nil
}

// ---- descubrimiento ----

// provider devuelve el proveedor descubierto, de la caché si es reciente. fresh la salta (la prueba de la conexión).
func (c *Client) provider(ctx context.Context, issuer string, fresh bool) (*oidc.Provider, error) {
	if err := c.CheckIssuer(issuer); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if cp, ok := c.cache[issuer]; ok && !fresh && time.Since(cp.at) < providerTTL {
		c.mu.Unlock()
		return cp.p, nil
	}
	c.mu.Unlock()
	op, err := oidc.NewProvider(c.ctx(ctx), issuer)
	if err != nil {
		return nil, fmt.Errorf("no pude descubrir la configuración del proveedor en %s: %w", issuer, err)
	}
	c.mu.Lock()
	if len(c.cache) > 256 {
		c.cache = map[string]cachedProvider{}
	}
	c.cache[issuer] = cachedProvider{p: op, at: time.Now()}
	c.mu.Unlock()
	return op, nil
}

// Probe descubre el proveedor sin usar la caché y resume lo que publica. No necesita secreto.
func (c *Client) Probe(ctx context.Context, issuer string) (Discovery, error) {
	op, err := c.provider(ctx, issuer, true)
	if err != nil {
		return Discovery{}, err
	}
	var meta struct {
		Issuer     string   `json:"issuer"`
		JWKSURI    string   `json:"jwks_uri"`
		PKCE       []string `json:"code_challenge_methods_supported"`
		Algs       []string `json:"id_token_signing_alg_values_supported"`
		ScopesList []string `json:"scopes_supported"`
	}
	if err := op.Claims(&meta); err != nil {
		return Discovery{}, err
	}
	ep := op.Endpoint()
	d := Discovery{Issuer: meta.Issuer, AuthorizationEndpoint: ep.AuthURL, TokenEndpoint: ep.TokenURL, JWKSURL: meta.JWKSURI, SigningAlgs: meta.Algs,
		PKCE: len(meta.PKCE) == 0 || contains(meta.PKCE, "S256"), ScopesOK: true}
	if len(meta.ScopesList) > 0 {
		for _, sc := range scopes {
			if !contains(meta.ScopesList, sc) {
				d.ScopesOK = false
			}
		}
	}
	if ep.AuthURL == "" || ep.TokenURL == "" || d.JWKSURL == "" {
		return d, errors.New("el proveedor no publica sus direcciones de autorización, de token o de claves")
	}
	return d, nil
}

func (c *Client) conf(op *oidc.Provider, cfg Config, redirect string) *oauth2.Config {
	return &oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: redirect, Endpoint: op.Endpoint(), Scopes: scopes}
}

// AuthURL es adonde se manda al navegador: código de autorización con PKCE (S256), `state` y `nonce`.
func (c *Client) AuthURL(ctx context.Context, cfg Config, redirect string, st social.State) (string, error) {
	op, err := c.provider(ctx, cfg.Issuer, false)
	if err != nil {
		return "", err
	}
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(st.Verifier), oidc.Nonce(st.Nonce)}
	if st.Reauth { // OpenID Connect: vuelve a identificar a la persona y, con max_age, el id_token tiene que traer auth_time
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	return c.conf(op, cfg, redirect).AuthCodeURL(st.State, opts...), nil
}

// Errores que la persona puede leer.
var (
	ErrNoIDToken = errors.New("el proveedor no devolvió el id_token")
	ErrNonce     = errors.New("el id_token no corresponde a esta petición (nonce)")
)

// Exchange cambia el código por tokens y verifica el id_token: firma con las claves del proveedor, emisor (iss), audiencia
// (aud igual al client_id), vencimiento y nonce.
func (c *Client) Exchange(ctx context.Context, cfg Config, redirect, code string, st social.State) (Claims, error) {
	op, err := c.provider(ctx, cfg.Issuer, false)
	if err != nil {
		return Claims{}, err
	}
	ctx = c.ctx(ctx)
	tok, err := c.conf(op, cfg, redirect).Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return Claims{}, fmt.Errorf("el proveedor no aceptó el código: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return Claims{}, ErrNoIDToken
	}
	return c.verify(ctx, op, cfg, raw, st.Nonce)
}

func (c *Client) verify(ctx context.Context, op *oidc.Provider, cfg Config, raw, nonce string) (Claims, error) {
	idt, err := op.Verifier(&oidc.Config{ClientID: cfg.ClientID, SupportedSigningAlgs: signingAlgs}).Verify(ctx, raw)
	if err != nil {
		return Claims{}, fmt.Errorf("el id_token no es válido: %w", err)
	}
	if nonce == "" || idt.Nonce != nonce {
		return Claims{}, ErrNonce
	}
	var cl struct {
		Email             string          `json:"email"`
		EmailVerified     json.RawMessage `json:"email_verified"`
		Name              string          `json:"name"`
		PreferredUsername string          `json:"preferred_username"`
		Picture           string          `json:"picture"`
		AMR               []string        `json:"amr"`
		AZP               string          `json:"azp"`
		AuthTime          int64           `json:"auth_time"`
	}
	if err := idt.Claims(&cl); err != nil {
		return Claims{}, fmt.Errorf("no pude leer los datos del id_token: %w", err)
	}
	var all map[string]json.RawMessage
	if err := idt.Claims(&all); err != nil {
		return Claims{}, fmt.Errorf("no pude leer los datos del id_token: %w", err)
	}
	if len(idt.Audience) > 1 && cl.AZP != cfg.ClientID { // OIDC Core 3.1.3.7: con varias audiencias, azp es el cliente
		return Claims{}, errors.New("el id_token tiene varias audiencias y no es para esta aplicación (azp)")
	}
	out := Claims{Issuer: idt.Issuer, Subject: idt.Subject, Email: strings.ToLower(strings.TrimSpace(cl.Email)), Name: strings.TrimSpace(cl.Name),
		PreferredUsername: cl.PreferredUsername, Picture: cl.Picture, AMR: cl.AMR, EmailVerified: parseBool(cl.EmailVerified),
		Groups: oidcGroups(all, cfg.GroupsClaim)}
	if cl.AuthTime > 0 {
		out.AuthTime = time.Unix(cl.AuthTime, 0)
	}
	return out, nil
}

// parseBool lee email_verified, que algunos proveedores mandan como texto ("true").
func parseBool(raw json.RawMessage) *bool {
	if len(raw) == 0 {
		return nil
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return &b
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch strings.ToLower(s) {
		case "true":
			t := true
			return &t
		case "false":
			f := false
			return &f
		}
	}
	return nil
}

// HasAMR dice si los métodos de autenticación de la persona incluyen alguno de los aceptados.
func HasAMR(got, accepted []string) bool {
	for _, a := range accepted {
		if contains(got, a) {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// RedirectURL es la dirección de retorno que se registra en el proveedor de la organización.
func RedirectURL(baseURL, ref string) string {
	return strings.TrimRight(baseURL, "/") + "/sso/" + url.PathEscape(ref) + "/callback"
}

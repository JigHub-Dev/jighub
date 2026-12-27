package sso

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Tokens OIDC de cargas de trabajo (el token que un trabajo de CI pide a GitHub Actions, GitLab CI u otro emisor). La verificación
// es la de un id_token (firma con las claves del emisor, iss) pero la audiencia, la vigencia y el sujeto los decide la política de
// confianza de jighub (internal/citrust), no un client_id. El descubrimiento y la caché de claves comparten el cliente HTTP con
// defensa contra SSRF del SSO: nunca se llama a una dirección que no sea la de un emisor que una persona dio de alta.

const (
	// WorkloadSkew es la tolerancia de reloj con el emisor: pequeña a propósito (un token de CI vive minutos).
	WorkloadSkew = 60 * time.Second
	// workloadMaxAhead es lo más lejos que puede estar el `exp`: el `jti` se guarda hasta entonces, así que se acota.
	workloadMaxAhead = 24 * time.Hour
	// unknownKeyGap es lo mínimo entre dos intentos con una clave (kid) que el emisor no publicaba: un cliente que manda `kid`
	// al azar no hace que jighub vuelva a pedir las claves del emisor en cada petición.
	unknownKeyGap = 10 * time.Second
	maxJWTSize    = 16 << 10
)

// WorkloadToken es lo que afirma el emisor de un token de CI, ya verificada la firma y el emisor.
type WorkloadToken struct {
	Issuer    string
	Subject   string
	JTI       string
	Audience  []string
	Expiry    time.Time
	IssuedAt  time.Time
	NotBefore time.Time
	Claims    map[string]any
}

// WorkloadCheck es lo que se exige además de la firma.
type WorkloadCheck struct {
	Now time.Time // vacío: ahora
	// SkipTime no comprueba la vigencia (exp, nbf, iat): la prueba de una política acepta un token de muestra ya vencido.
	SkipTime bool
}

// PeekIssuer lee el `iss` de un JWT SIN verificarlo. Solo sirve para saber qué políticas mirar: nada de lo que dice el token se
// cree hasta que VerifyWorkload comprueba la firma con las claves de ese emisor.
func PeekIssuer(raw string) (string, bool) {
	if len(raw) > maxJWTSize {
		return "", false
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	var p struct {
		Iss string `json:"iss"`
	}
	if json.Unmarshal(b, &p) != nil || p.Iss == "" || len(p.Iss) > 2048 {
		return "", false
	}
	return p.Iss, true
}

// PeekClaims lee los claims de un JWT SIN verificarlo: solo para que la prueba de una política enseñe qué trae un token cuya
// firma no se pudo comprobar. Nada de esto se usa para decidir.
func PeekClaims(raw string) (map[string]any, bool) {
	if len(raw) > maxJWTSize {
		return nil, false
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, false
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

// CheckWorkloadIssuer comprueba, sin caché, que un emisor publica su descubrimiento y sus claves: se usa al dar de alta una
// política con un emisor propio.
func (c *Client) CheckWorkloadIssuer(ctx context.Context, issuer string) error {
	if _, err := c.provider(ctx, issuer, true); err != nil {
		return err
	}
	c.wmu.Lock()
	delete(c.wissuer, issuer)
	c.wmu.Unlock()
	_, err := c.workloadIssuer(ctx, issuer)
	return err
}

func jwtKID(raw string) string {
	head, _, _ := strings.Cut(raw, ".")
	b, err := base64.RawURLEncoding.DecodeString(head)
	if err != nil {
		return ""
	}
	var h struct {
		Kid string `json:"kid"`
	}
	_ = json.Unmarshal(b, &h)
	return h.Kid
}

// limitedKeys envuelve el conjunto de claves remoto: una clave que nunca se vio verificar solo vuelve a pedir las claves al
// emisor si pasó unknownKeyGap desde el último intento fallido.
type limitedKeys struct {
	inner oidc.KeySet
	now   func() time.Time

	mu       sync.Mutex
	known    map[string]bool
	lastMiss time.Time
}

func (k *limitedKeys) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	kid := jwtKID(jwt)
	k.mu.Lock()
	known := k.known[kid]
	gated := !known && !k.lastMiss.IsZero() && k.now().Sub(k.lastMiss) < unknownKeyGap
	k.mu.Unlock()
	if gated {
		return nil, idioma.NuevoError(textos.EnjambreAccesoCiClaveDesconocida)
	}
	out, err := k.inner.VerifySignature(ctx, jwt)
	k.mu.Lock()
	defer k.mu.Unlock()
	if err != nil {
		if !known {
			k.lastMiss = k.now()
		}
		return nil, err
	}
	if len(k.known) >= 64 {
		k.known = map[string]bool{}
	}
	k.known[kid] = true
	return out, nil
}

type workloadIssuer struct {
	keys *limitedKeys
	at   time.Time
}

// workloadIssuer devuelve las claves del emisor, de la caché si es reciente (providerTTL).
func (c *Client) workloadIssuer(ctx context.Context, issuer string) (*workloadIssuer, error) {
	op, err := c.provider(ctx, issuer, false)
	if err != nil {
		return nil, err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if wi, ok := c.wissuer[issuer]; ok && time.Since(wi.at) < providerTTL {
		return wi, nil
	}
	var meta struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := op.Claims(&meta); err != nil || meta.JWKSURI == "" {
		return nil, idioma.NuevoError(textos.EnjambreAccesoCiSinJwks)
	}
	u, err := url.Parse(meta.JWKSURI)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && !(c.allowPrivate && u.Scheme == "http")) {
		return nil, idioma.NuevoError(textos.EnjambreAccesoCiJwksNoHttps)
	}
	wi := &workloadIssuer{keys: &limitedKeys{inner: oidc.NewRemoteKeySet(c.ctx(context.Background()), meta.JWKSURI), now: time.Now, known: map[string]bool{}}, at: time.Now()}
	if c.wissuer == nil || len(c.wissuer) > 256 {
		c.wissuer = map[string]*workloadIssuer{}
	}
	c.wissuer[issuer] = wi
	return wi, nil
}

// VerifyWorkload verifica un token de CI contra su emisor: firma (con las claves que el emisor publica), `iss` y, salvo SkipTime,
// vigencia con WorkloadSkew de tolerancia. Exige `jti`. La audiencia y los claims los comprueba quien llama contra su política.
// Los errores son para el registro interno: no se devuelven tal cual a quien presentó el token.
func (c *Client) VerifyWorkload(ctx context.Context, issuer, raw string, chk WorkloadCheck) (WorkloadToken, error) {
	if len(raw) > maxJWTSize {
		return WorkloadToken{}, idioma.NuevoError(textos.EnjambreAccesoCiTokenLargo)
	}
	wi, err := c.workloadIssuer(ctx, issuer)
	if err != nil {
		return WorkloadToken{}, err
	}
	v := oidc.NewVerifier(issuer, wi.keys, &oidc.Config{SupportedSigningAlgs: signingAlgs, SkipClientIDCheck: true, SkipExpiryCheck: true})
	idt, err := v.Verify(c.ctx(ctx), raw)
	if err != nil {
		return WorkloadToken{}, &errDato{say: textos.EnjambreAccesoCiTokenNoValido.T, cause: err}
	}
	tok := WorkloadToken{Issuer: idt.Issuer, Subject: idt.Subject, Audience: idt.Audience, Expiry: idt.Expiry, IssuedAt: idt.IssuedAt}
	var all map[string]any
	if err := idt.Claims(&all); err != nil {
		return WorkloadToken{}, idioma.NuevoError(textos.EnjambreAccesoCiSinClaims)
	}
	tok.Claims = all
	tok.JTI, _ = all["jti"].(string)
	if nbf, ok := all["nbf"].(float64); ok {
		tok.NotBefore = time.Unix(int64(nbf), 0)
	}
	if tok.JTI == "" || len(tok.JTI) > 256 {
		return tok, idioma.NuevoError(textos.EnjambreAccesoCiSinJti)
	}
	if chk.SkipTime {
		return tok, nil
	}
	now := chk.Now
	if now.IsZero() {
		now = time.Now()
	}
	switch {
	case tok.Expiry.IsZero():
		return tok, idioma.NuevoError(textos.EnjambreAccesoCiSinExp)
	case now.After(tok.Expiry.Add(WorkloadSkew)):
		return tok, idioma.NuevoError(textos.EnjambreAccesoCiVencido)
	case tok.Expiry.After(now.Add(workloadMaxAhead)):
		return tok, idioma.NuevoError(textos.EnjambreAccesoCiDemasiadoLargo)
	case !tok.NotBefore.IsZero() && tok.NotBefore.After(now.Add(WorkloadSkew)):
		return tok, idioma.NuevoError(textos.EnjambreAccesoCiAunNo)
	case !tok.IssuedAt.IsZero() && tok.IssuedAt.After(now.Add(WorkloadSkew)):
		return tok, idioma.NuevoError(textos.EnjambreAccesoCiFuturo)
	}
	return tok, nil
}

package tokens_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

const (
	issuer = "https://hub.example.com"
	aud    = "https://jigd.example.com"
)

var b64 = base64.RawURLEncoding

type xenv struct {
	*env
	master []byte
	keys   *tokens.Keyring
	ex     *tokens.Exchanger
}

func newXEnv(t *testing.T) *xenv {
	t.Helper()
	e := newEnv(t)
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	keys, err := tokens.NewKeyring(context.Background(), e.q, master)
	if err != nil {
		t.Fatal(err)
	}
	return &xenv{env: e, master: master, keys: keys, ex: tokens.NewExchanger(e.tok, keys, e.az, e.q, issuer, []string{aud})}
}

func (x *xenv) pat(t *testing.T, owner store.User, by store.User, perms []authz.Action, projects ...store.Project) string {
	t.Helper()
	var ids []uuid.UUID
	for _, p := range projects {
		ids = append(ids, p.ID)
	}
	raw, _, err := x.tok.Create(context.Background(), x.caller(by), tokens.CreateInput{Owner: owner, Name: "t", Permissions: perms, ProjectIDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (x *xenv) exchange(raw string, mut func(*tokens.ExchangeRequest)) (tokens.ExchangeResponse, *tokens.OAuthError) {
	r := tokens.ExchangeRequest{GrantType: tokens.GrantTokenExchange, SubjectToken: raw, Audience: aud, IP: "198.51.100.8"}
	if mut != nil {
		mut(&r)
	}
	return x.ex.Exchange(context.Background(), r)
}

func (x *xenv) verify(t *testing.T, tok string) tokens.Claims {
	t.Helper()
	c, err := tokens.Verify(tok, x.keys.JWKS(context.Background()), tokens.VerifyOptions{Issuer: issuer, Audience: aud})
	if err != nil {
		t.Fatalf("el token debería verificar: %v", err)
	}
	return c
}

func TestIntercambioFeliz(t *testing.T) {
	x := newXEnv(t)
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead, authz.ProjectLand})
	resp, oe := x.exchange(raw, nil)
	if oe != nil {
		t.Fatal(oe)
	}
	if resp.TokenType != "Bearer" || resp.ExpiresIn != 300 || resp.IssuedTokenType != tokens.TypeAccessToken {
		t.Fatalf("respuesta: %+v", resp)
	}
	c := x.verify(t, resp.AccessToken)
	if c.Sub != "ana" || c.UID != x.person.ID.String() || c.Handle != "ana" || c.Kind != "person" || c.Human != "ana" || c.Exp-c.Iat != 300 || c.ClientID == "" || c.Jti == "" {
		t.Fatalf("reclamaciones: %+v", c)
	}
	// Ana es contribuidora en el privado (directo) y de la org en el interno; el token lleva leer y entrar cambios.
	if c.Scope != "project:abierto:land project:abierto:read project:cerrado:land project:cerrado:read" {
		t.Fatalf("alcance: %q", c.Scope)
	}
	// La cabecera es RFC 9068 + RFC 9864.
	parts := strings.Split(resp.AccessToken, ".")
	var h map[string]string
	hb, _ := b64.DecodeString(parts[0])
	_ = json.Unmarshal(hb, &h)
	if h["alg"] != "Ed25519" || h["typ"] != "at+jwt" || h["kid"] == "" {
		t.Fatalf("cabecera: %v", h)
	}
	// Queda en la auditoría.
	var n int
	if err := x.env.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action = 'token.exchanged' AND actor_id = $1", x.person.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría del intercambio: %d %v", n, err)
	}
}

func TestAlcanceNuncaMayor(t *testing.T) {
	x := newXEnv(t)
	// Beto es contribuidor de la org pero no tiene acceso al privado.
	raw := x.pat(t, x.other, x.other, []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectApprove})
	resp, oe := x.exchange(raw, nil)
	if oe != nil {
		t.Fatal(oe)
	}
	c := x.verify(t, resp.AccessToken)
	if c.Scope != "project:abierto:land project:abierto:read" {
		t.Fatalf("Beto no recibe lo que no tiene ni lo que su rol no da (approve): %q", c.Scope)
	}
	// Pedir de más es un error, no un recorte silencioso.
	for _, bad := range []string{"project:cerrado:read", "project:abierto:approve", "jig:read", "*:read", "abierto:read", "nada"} {
		if _, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = bad }); oe == nil || oe.Code != "invalid_scope" {
			t.Errorf("scope %q debería fallar con invalid_scope: %v", bad, oe)
		}
	}
	// `all:read` sin ser de la administración no falla: da la lectura de los proyectos que sí tiene.
	if some, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = "all:read" }); oe != nil || some.Scope != "project:abierto:read" {
		t.Fatalf("all:read por proyecto: %v %q", oe, some.Scope)
	}
	// Ni quien sí puede aprobar recibe un token para aprobar en jigd, y se le dice dónde hacerlo.
	owner := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead, authz.ProjectApprove})
	all, oe := x.exchange(owner, nil)
	if oe != nil || strings.Contains(x.verify(t, all.AccessToken).Scope, ":approve") {
		t.Fatalf("se emitió approve: %v %q", oe, x.verify(t, all.AccessToken).Scope)
	}
	if _, oe := x.exchange(owner, func(r *tokens.ExchangeRequest) { r.Scope = "project:abierto:approve" }); oe == nil || !strings.Contains(oe.Desc, "en jighub") {
		t.Fatalf("sin decir dónde se aprueba: %v", oe)
	}
	// Reducir sí se puede (el alcance pedido tiene que ser exactamente uno de los concedidos).
	resp, oe = x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = "project:abierto:read" })
	if oe != nil || x.verify(t, resp.AccessToken).Scope != "project:abierto:read" {
		t.Fatalf("project:abierto:read: %v %+v", oe, resp)
	}
	// El token limitado a un proyecto solo recibe ese.
	only := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead}, x.priv)
	resp, oe = x.exchange(only, nil)
	if oe != nil || x.verify(t, resp.AccessToken).Scope != "project:cerrado:read" {
		t.Fatalf("token por proyecto: %v %+v", oe, resp)
	}
}

func TestIntercambioRechazos(t *testing.T) {
	x := newXEnv(t)
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead})
	cases := []struct {
		name string
		mut  func(*tokens.ExchangeRequest)
		tok  string
		code string
	}{
		{"otro grant_type", func(r *tokens.ExchangeRequest) { r.GrantType = "client_credentials" }, raw, "unsupported_grant_type"},
		{"sin token", nil, "", "invalid_request"},
		{"token inventado", nil, "jh_pat_" + strings.Repeat("z", 40), "invalid_grant"},
		{"audiencia desconocida", func(r *tokens.ExchangeRequest) { r.Audience = "https://otro-jigd.example.com" }, raw, "invalid_target"},
		{"tipo de token raro", func(r *tokens.ExchangeRequest) { r.SubjectTokenType = "urn:ietf:params:oauth:token-type:saml2" }, raw, "invalid_request"},
		{"tipo pedido raro", func(r *tokens.ExchangeRequest) { r.RequestedTokenType = "urn:x:y" }, raw, "invalid_request"},
	}
	for _, c := range cases {
		_, oe := x.exchange(c.tok, c.mut)
		if oe == nil || oe.Code != c.code {
			t.Errorf("%s: %v, se esperaba %s", c.name, oe, c.code)
		}
	}
	// Un JWT de jighub no sirve como token largo (no se encadena).
	resp, _ := x.exchange(raw, nil)
	if _, oe := x.exchange(resp.AccessToken, nil); oe == nil || oe.Code != "invalid_grant" {
		t.Errorf("un JWT no se vuelve a intercambiar: %v", oe)
	}
	// Revocado.
	list, _ := x.tok.List(context.Background(), x.caller(x.person), x.person)
	if err := x.tok.Revoke(context.Background(), x.caller(x.person), list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, oe := x.exchange(raw, nil); oe == nil || oe.Code != "invalid_grant" {
		t.Errorf("revocado: %v", oe)
	}
	// Dos audiencias: hay que elegir.
	x.ex.Audiences = []string{aud, "https://jigd2.example.com"}
	raw2 := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead})
	if _, oe := x.exchange(raw2, func(r *tokens.ExchangeRequest) { r.Audience = "" }); oe == nil || oe.Code != "invalid_target" {
		t.Errorf("sin audience y con dos jigd: %v", oe)
	}
	if _, oe := x.exchange(raw2, func(r *tokens.ExchangeRequest) { r.Audience = "https://jigd2.example.com" }); oe != nil {
		t.Errorf("la segunda audiencia es válida: %v", oe)
	}
}

func TestAgenteEnElToken(t *testing.T) {
	x := newXEnv(t)
	raw := x.pat(t, x.agent, x.person, []authz.Action{authz.ProjectRead})
	resp, oe := x.exchange(raw, nil)
	if oe != nil {
		t.Fatal(oe)
	}
	c := x.verify(t, resp.AccessToken)
	if c.Kind != "agent" || c.Handle != "claude-ana" || c.Human != "ana" || c.Responsible != "user:"+x.person.ID.String() || c.ResponsibleKind != "person" {
		t.Fatalf("un agente declara su responsable: %+v", c)
	}
	// Su alcance sale de lo que el agente puede, no de lo que puede su responsable: aquí solo ve lo no privado.
	if c.Scope != "" && strings.Contains(c.Scope, "cerrado") {
		t.Fatalf("el agente no hereda el acceso privado de su responsable: %q", c.Scope)
	}
}

func TestVerificacionRechaza(t *testing.T) {
	x := newXEnv(t)
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead})
	resp, oe := x.exchange(raw, nil)
	if oe != nil {
		t.Fatal(oe)
	}
	good := resp.AccessToken
	jwks := x.keys.JWKS(context.Background())
	opts := tokens.VerifyOptions{Issuer: issuer, Audience: aud}
	parts := strings.Split(good, ".")
	enc := func(v any) string { b, _ := json.Marshal(v); return b64.EncodeToString(b) }
	var hdr map[string]any
	hb, _ := b64.DecodeString(parts[0])
	_ = json.Unmarshal(hb, &hdr)
	var claims map[string]any
	cb, _ := b64.DecodeString(parts[1])
	_ = json.Unmarshal(cb, &claims)

	withHeader := func(k string, v any) string {
		h := map[string]any{}
		for kk, vv := range hdr {
			h[kk] = vv
		}
		h[k] = v
		return enc(h) + "." + parts[1] + "." + parts[2]
	}
	withClaims := func(k string, v any) string {
		c := map[string]any{}
		for kk, vv := range claims {
			c[kk] = vv
		}
		c[k] = v
		return parts[0] + "." + enc(c) + "." + parts[2]
	}
	cases := map[string]string{
		"alg none":           withHeader("alg", "none"),
		"alg HS256":          withHeader("alg", "HS256"),
		"alg EdDSA viejo":    withHeader("alg", "EdDSA"),
		"typ equivocado":     withHeader("typ", "JWT"),
		"kid desconocido":    withHeader("kid", "otro"),
		"sin kid":            withHeader("kid", ""),
		"contenido alterado": withClaims("sub", "11111111-1111-1111-1111-111111111111"),
		"firma truncada":     parts[0] + "." + parts[1] + "." + parts[2][:10],
		"sin firma":          parts[0] + "." + parts[1] + ".",
		"basura":             "no.es.un.jwt",
	}
	for name, tok := range cases {
		if _, err := tokens.Verify(tok, jwks, opts); err == nil {
			t.Errorf("%s: debería rechazarse", name)
		}
	}
	// Reclamaciones: se firman de verdad con la clave activa para probar la validación de contenido.
	kid, priv, err := x.keys.Active(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sign := func(mod func(map[string]any)) string {
		c := map[string]any{}
		for k, v := range claims {
			c[k] = v
		}
		mod(c)
		h := enc(map[string]any{"alg": "Ed25519", "typ": "at+jwt", "kid": kid})
		in := h + "." + enc(c)
		return in + "." + b64.EncodeToString(ed25519.Sign(priv, []byte(in)))
	}
	now := time.Now().Unix()
	for name, mod := range map[string]func(map[string]any){
		"aud ajeno":       func(c map[string]any) { c["aud"] = "https://otro" },
		"iss ajeno":       func(c map[string]any) { c["iss"] = "https://malo" },
		"vencido":         func(c map[string]any) { c["iat"], c["exp"] = now-900, now-600 },
		"vive 10 minutos": func(c map[string]any) { c["iat"], c["exp"] = now, now+600 },
		"del futuro":      func(c map[string]any) { c["nbf"], c["iat"], c["exp"] = now+3600, now+3600, now+3900 },
		"sin jti":         func(c map[string]any) { delete(c, "jti") },
		"sin client_id":   func(c map[string]any) { delete(c, "client_id") },
	} {
		if _, err := tokens.Verify(sign(mod), jwks, opts); err == nil {
			t.Errorf("%s: debería rechazarse", name)
		}
	}
	if _, err := tokens.Verify(sign(func(map[string]any) {}), jwks, opts); err != nil {
		t.Errorf("el control firmado a mano debería valer: %v", err)
	}
	// Ligadura DPoP exigida pero el token no la lleva.
	if _, err := tokens.Verify(good, jwks, tokens.VerifyOptions{Issuer: issuer, Audience: aud, JKT: "abc"}); err == nil {
		t.Error("un token sin cnf no sirve donde se exige DPoP")
	}
}

func TestRotacionDeClaves(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead})
	before, _ := x.exchange(raw, nil)
	oldKid := x.verifyKid(t, before.AccessToken)
	newKid, err := x.keys.Rotate(ctx)
	if err != nil || newKid == oldKid {
		t.Fatalf("rotar: %v %s", err, newKid)
	}
	jw := x.keys.JWKS(ctx)
	if len(jw.Keys) != 2 {
		t.Fatalf("JWKS con la nueva y la retirada: %d", len(jw.Keys))
	}
	for _, k := range jw.Keys {
		if k.Kty != "OKP" || k.Crv != "Ed25519" || k.Alg != "Ed25519" || k.Use != "sig" || k.Kid == "" {
			t.Fatalf("forma del JWK: %+v", k)
		}
		if th, _ := k.Thumbprint(); th != k.Kid {
			t.Fatalf("el kid es la huella RFC 7638: %s vs %s", th, k.Kid)
		}
	}
	// El token anterior sigue valiendo (clave retirada pero publicada) y la nueva no firma hasta llevar un rato publicada.
	x.verify(t, before.AccessToken)
	meanwhile, _ := x.exchange(raw, nil)
	if x.verifyKid(t, meanwhile.AccessToken) != oldKid {
		t.Fatal("recién rotada, se sigue firmando con la anterior")
	}
	age(t, x.env, tokens.KeyActivateAfter+time.Minute)
	x.keys.JWKS(ctx) // relee la base
	after, _ := x.exchange(raw, nil)
	if x.verifyKid(t, after.AccessToken) != newKid {
		t.Fatal("pasado el plazo se firma con la clave nueva")
	}
	// Pasado el plazo de descarte la vieja sale del JWKS.
	if _, err := x.env.pool.Exec(ctx, "UPDATE signing_keys SET drop_at = now() - interval '1 minute' WHERE kid = $1", oldKid); err != nil {
		t.Fatal(err)
	}
	if rotated, err := x.keys.RotateIfOld(ctx); err != nil || rotated {
		t.Fatalf("una clave reciente no se rota sola: %v %v", rotated, err)
	}
}

func TestLaClavePrivadaNoSaleEnClaro(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	k1, err := tokens.NewKeyring(ctx, e.q, master)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := e.q.ListSigningKeys(ctx)
	if len(rows) != 1 || len(rows[0].PrivateWrapped) <= 32 {
		t.Fatalf("la privada va cifrada (semilla + etiqueta + nonce): %d bytes", len(rows[0].PrivateWrapped))
	}
	// Otro proceso con la misma clave maestra firma con la misma clave.
	k2, err := tokens.NewKeyring(ctx, e.q, master)
	if err != nil {
		t.Fatal(err)
	}
	a, _, _ := k1.Active(ctx)
	b, _, _ := k2.Active(ctx)
	if a != b {
		t.Fatal("misma base y misma clave maestra, misma clave activa")
	}
	// Con otra clave maestra la fila no se abre: se crea una activa nueva en vez de firmar con basura.
	other := make([]byte, 32)
	_, _ = rand.Read(other)
	k3, err := tokens.NewKeyring(ctx, e.q, other)
	if err != nil {
		t.Fatal(err)
	}
	c, _, _ := k3.Active(ctx)
	if c == a {
		t.Fatal("sin la clave maestra no se puede usar la clave guardada")
	}
}

// ---- DPoP ----

type proofKey struct {
	alg string
	ed  ed25519.PrivateKey
	ec  *ecdsa.PrivateKey
	jwk map[string]any
	htu string
	htm string
	iat int64
	jti string
	mod func(h, c map[string]any)
}

func newProofKey(alg string) *proofKey {
	p := &proofKey{alg: alg, htu: issuer + "/oauth/token", htm: "POST", iat: time.Now().Unix(), jti: "j-" + time.Now().Format("150405.000000000")}
	switch alg {
	case "Ed25519":
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		p.ed = priv
		p.jwk = map[string]any{"kty": "OKP", "crv": "Ed25519", "x": b64.EncodeToString(pub)}
	case "ES256":
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		p.ec = k
		x, y := k.PublicKey.X.FillBytes(make([]byte, 32)), k.PublicKey.Y.FillBytes(make([]byte, 32))
		p.jwk = map[string]any{"kty": "EC", "crv": "P-256", "x": b64.EncodeToString(x), "y": b64.EncodeToString(y)}
	}
	return p
}

func (p *proofKey) proof() string {
	h := map[string]any{"typ": "dpop+jwt", "alg": p.alg, "jwk": p.jwk}
	c := map[string]any{"jti": p.jti, "htm": p.htm, "htu": p.htu, "iat": p.iat}
	if p.mod != nil {
		p.mod(h, c)
	}
	hb, _ := json.Marshal(h)
	cb, _ := json.Marshal(c)
	in := b64.EncodeToString(hb) + "." + b64.EncodeToString(cb)
	var sig []byte
	switch p.alg {
	case "Ed25519":
		sig = ed25519.Sign(p.ed, []byte(in))
	case "ES256":
		d := sha256.Sum256([]byte(in))
		r, s, _ := ecdsa.Sign(rand.Reader, p.ec, d[:])
		sig = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	}
	return in + "." + b64.EncodeToString(sig)
}

func (p *proofKey) jkt() string {
	var canon string
	if p.alg == "Ed25519" {
		canon = `{"crv":"Ed25519","kty":"OKP","x":"` + p.jwk["x"].(string) + `"}`
	} else {
		canon = `{"crv":"P-256","kty":"EC","x":"` + p.jwk["x"].(string) + `","y":"` + p.jwk["y"].(string) + `"}`
	}
	s := sha256.Sum256([]byte(canon))
	return b64.EncodeToString(s[:])
}

func TestDPoP(t *testing.T) {
	x := newXEnv(t)
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead})
	for _, alg := range []string{"ES256", "Ed25519"} {
		pk := newProofKey(alg)
		resp, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.DPoP = pk.proof() })
		if oe != nil {
			t.Fatalf("%s: %v", alg, oe)
		}
		if resp.TokenType != "DPoP" {
			t.Fatalf("%s: token_type %q", alg, resp.TokenType)
		}
		c, err := tokens.Verify(resp.AccessToken, x.keys.JWKS(context.Background()), tokens.VerifyOptions{Issuer: issuer, Audience: aud, JKT: pk.jkt()})
		if err != nil || c.Cnf == nil || c.Cnf.JKT != pk.jkt() {
			t.Fatalf("%s: cnf.jkt debe ser la huella de la clave del cliente: %v %+v", alg, err, c.Cnf)
		}
		// Otra clave no es la ligada.
		if _, err := tokens.Verify(resp.AccessToken, x.keys.JWKS(context.Background()), tokens.VerifyOptions{Issuer: issuer, Audience: aud, JKT: newProofKey(alg).jkt()}); err == nil {
			t.Errorf("%s: el token no sirve con otra clave", alg)
		}
		// La misma prueba no se repite.
		if _, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.DPoP = pk.proof() }); oe == nil || oe.Code != "invalid_dpop_proof" {
			t.Errorf("%s: una prueba repetida debe rechazarse: %v", alg, oe)
		}
	}
	bad := map[string]func(*proofKey){
		"htu ajeno":       func(p *proofKey) { p.htu = "https://otro.example.com/oauth/token" },
		"htm GET":         func(p *proofKey) { p.htm = "GET" },
		"iat viejo":       func(p *proofKey) { p.iat -= 3600 },
		"iat futuro":      func(p *proofKey) { p.iat += 3600 },
		"sin jti":         func(p *proofKey) { p.mod = func(h, c map[string]any) { delete(c, "jti") } },
		"sin jwk":         func(p *proofKey) { p.mod = func(h, c map[string]any) { delete(h, "jwk") } },
		"typ equivocado":  func(p *proofKey) { p.mod = func(h, c map[string]any) { h["typ"] = "JWT" } },
		"alg none":        func(p *proofKey) { p.mod = func(h, c map[string]any) { h["alg"] = "none" } },
		"alg EdDSA viejo": func(p *proofKey) { p.mod = func(h, c map[string]any) { h["alg"] = "EdDSA" } },
		"jwk privado": func(p *proofKey) {
			p.mod = func(h, c map[string]any) {
				j := map[string]any{}
				for k, v := range p.jwk {
					j[k] = v
				}
				j["d"] = "AAAA"
				h["jwk"] = j
			}
		},
		"firma de otra clave": func(p *proofKey) {
			other := newProofKey("ES256")
			p.mod = func(h, c map[string]any) { h["jwk"] = other.jwk }
		},
	}
	for name, mutate := range bad {
		pk := newProofKey("ES256")
		pk.jti = "bad-" + name
		mutate(pk)
		if _, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.DPoP = pk.proof() }); oe == nil || oe.Code != "invalid_dpop_proof" {
			t.Errorf("%s: debería rechazarse con invalid_dpop_proof: %v", name, oe)
		}
	}
	// Con DPoP obligatorio, sin prueba no hay token.
	x.ex.RequireDPoP = true
	if _, oe := x.exchange(raw, nil); oe == nil || oe.Code != "invalid_dpop_proof" {
		t.Errorf("DPoP obligatorio: %v", oe)
	}
}

// ---- HTTP ----

func TestEndpoints(t *testing.T) {
	x := newXEnv(t)
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead})
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", x.ex.HandleToken)
	mux.HandleFunc("GET /.well-known/jwks.json", x.ex.HandleJWKS)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", x.ex.HandleMetadata)

	post := func(form url.Values, ct string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", ct)
		req.RemoteAddr = "198.51.100.77:4000"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	form := url.Values{"grant_type": {tokens.GrantTokenExchange}, "subject_token": {raw}, "subject_token_type": {tokens.TypeAccessToken}, "audience": {aud}, "scope": {"project:abierto:read"}}
	w := post(form, "application/x-www-form-urlencoded")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("intercambio por HTTP: %d %s %v", w.Code, w.Body.String(), w.Header())
	}
	var resp tokens.ExchangeResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	x.verify(t, resp.AccessToken)
	// `resource` (RFC 8707) vale como audience.
	form.Del("audience")
	form.Set("resource", aud)
	if w := post(form, "application/x-www-form-urlencoded"); w.Code != 200 {
		t.Fatalf("resource como audience: %d %s", w.Code, w.Body.String())
	}
	// Errores con el formato de RFC 6749.
	if w := post(form, "application/json"); w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_request") {
		t.Fatalf("content-type equivocado: %d %s", w.Code, w.Body.String())
	}
	form.Set("subject_token", "jh_pat_"+strings.Repeat("q", 40))
	if w := post(form, "application/x-www-form-urlencoded"); w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_grant") {
		t.Fatalf("token malo: %d %s", w.Code, w.Body.String())
	}
	// El secreto no viaja por la URL.
	req := httptest.NewRequest("POST", "/oauth/token?subject_token="+raw+"&grant_type="+url.QueryEscape(tokens.GrantTokenExchange), nil)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, req)
	if w2.Code != 400 {
		t.Fatalf("parámetros en la URL no se aceptan: %d", w2.Code)
	}
	// Límite de peticiones.
	x.ex.Allow = func(ip string) (string, time.Duration, bool) {
		return "máximo de 60 por minuto", 40 * time.Second, false
	}
	if w := post(form, "application/x-www-form-urlencoded"); w.Code != 429 || w.Header().Get("Retry-After") != "40" ||
		!strings.Contains(w.Body.String(), `"slow_down"`) || !strings.Contains(w.Body.String(), "máximo de 60 por minuto") {
		t.Fatalf("límite: %d %q %s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
	}
	// JWKS y metadatos.
	jw := httptest.NewRecorder()
	mux.ServeHTTP(jw, httptest.NewRequest("GET", "/.well-known/jwks.json", nil))
	var set tokens.JWKS
	if err := json.Unmarshal(jw.Body.Bytes(), &set); err != nil || len(set.Keys) == 0 || jw.Header().Get("Cache-Control") == "" {
		t.Fatalf("JWKS: %v %s", err, jw.Body.String())
	}
	if strings.Contains(jw.Body.String(), `"d"`) {
		t.Fatal("el JWKS no puede llevar claves privadas")
	}
	md := httptest.NewRecorder()
	mux.ServeHTTP(md, httptest.NewRequest("GET", "/.well-known/oauth-authorization-server", nil))
	var meta map[string]any
	_ = json.Unmarshal(md.Body.Bytes(), &meta)
	if meta["issuer"] != issuer || meta["token_endpoint"] != issuer+"/oauth/token" || meta["jwks_uri"] != issuer+"/.well-known/jwks.json" {
		t.Fatalf("metadatos: %v", meta)
	}
}

// ---- auxiliares de prueba ----

func (x *xenv) verifyKid(t *testing.T, tok string) string {
	t.Helper()
	hb, _ := b64.DecodeString(strings.Split(tok, ".")[0])
	var h struct{ Kid string }
	_ = json.Unmarshal(hb, &h)
	return h.Kid
}

var _ = pgtype.Timestamptz{}

// Formato de alcances de jigd (A7): `project:<nombre>:<op>` por proyecto, y `all:<op>` solo para quien administra la instalación
// (alcance_all_test.go). Un proyecto llamado jig, all o project no es ambiguo.
func TestAlcancesProjectYAll(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	mk := func(slug, jigd string) {
		if _, err := x.q.CreateProject(ctx, store.CreateProjectParams{OrgID: x.org.ID, Slug: slug, Name: slug, JigdProject: jigd, Visibility: "internal"}); err != nil {
			t.Fatal(err)
		}
	}
	mk("jig", "jig")
	mk("todos", "all")
	mk("proy", "project")
	mk("raro", "a:b") // jigd no admite «:» en un nombre: no se puede expresar y se omite
	raw := x.pat(t, x.other, x.other, []authz.Action{authz.ProjectRead})
	const mine = "project:abierto:read project:all:read project:jig:read project:project:read"
	scopeFor := func(all []string, err error) string {
		x.ex.JigdProjects = func(context.Context) ([]string, error) { return all, err }
		resp, oe := x.exchange(raw, nil)
		if oe != nil {
			t.Fatal(oe)
		}
		return x.verify(t, resp.AccessToken).Scope
	}
	// Sin lista de proyectos de jigd no se puede probar que sea «todos»: solo proyectos concretos.
	x.ex.JigdProjects = nil
	resp, _ := x.exchange(raw, nil)
	if s := x.verify(t, resp.AccessToken).Scope; s != mine {
		t.Fatalf("sin lista de jigd: %q", s)
	}
	// Beto no lee cerrado (privado) y jigd lo tiene: `all:read` sería una mentira.
	if s := scopeFor([]string{"abierto", "cerrado", "jig", "all", "project"}, nil); s != mine {
		t.Fatalf("no es «todos»: %q", s)
	}
	// Aunque jigd solo tenga proyectos que Beto lee, no es de la administración: nada de `all:`.
	if s := scopeFor([]string{"abierto", "jig", "all", "project"}, nil); s != mine {
		t.Fatalf("sin administrar: %q", s)
	}
	// Un jigd que no responde: solo los concretos.
	if s := scopeFor(nil, context.DeadlineExceeded); s != mine {
		t.Fatalf("jigd caído: %q", s)
	}
	// Se puede pedir un subconjunto exacto, y `all:read` da los de cada proyecto; el formato viejo no se acepta.
	x.ex.JigdProjects = func(context.Context) ([]string, error) { return []string{"abierto", "jig", "all", "project"}, nil }
	for _, ok := range []string{"all:read", "project:jig:read", "project:all:read project:abierto:read"} {
		if _, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = ok }); oe != nil {
			t.Errorf("%q debería concederse: %v", ok, oe)
		}
	}
	for _, bad := range []string{"jig:read", "*:read", "project:*:read", "project:a:b:read", "project:cerrado:read"} {
		if _, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = bad }); oe == nil || oe.Code != "invalid_scope" {
			t.Errorf("%q debería ser invalid_scope: %v", bad, oe)
		}
	}
}

// Ningún canje da `all:create`, ni a quien puede crear proyectos en jighub: se crean en jighub, que usa su identidad de servicio.
func TestElCanjeNoCreaProyectos(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	if err := x.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: x.org.ID, UserID: x.person.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.OrgProjectCreate})
	resp, oe := x.exchange(raw, nil)
	if oe != nil {
		t.Fatal(oe)
	}
	if got := x.verify(t, resp.AccessToken).Scope; strings.Contains(got, ":create") {
		t.Fatalf("el canje dio crear: %q", got)
	}
	_, oe = x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = "all:create" })
	if oe == nil || !strings.Contains(oe.Desc, "créalo primero en jighub") {
		t.Fatalf("pedirlo dice dónde se crea: %v", oe)
	}
	// El permiso del token largo sigue valiendo para crear por la API de jighub.
	if !authz.IsTokenGrantable(authz.OrgProjectCreate) || authz.ActionLabel(authz.OrgProjectCreate) != "Crear proyectos" {
		t.Fatal("org.project.create es un permiso de token")
	}
}

// Dos réplicas comparten la base: una prueba DPoP ya usada en una no vale en la otra.
func TestDPoPProofIsRejectedByAnotherReplica(t *testing.T) {
	x := newXEnv(t)
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead})
	proof := newProofKey("Ed25519").proof()
	with := func(r *tokens.ExchangeRequest) { r.DPoP = proof }
	if _, oe := x.exchange(raw, with); oe != nil {
		t.Fatalf("primer uso: %v", oe)
	}
	x.ex = tokens.NewExchanger(x.tok, x.keys, x.az, x.q, issuer, []string{aud})
	if _, oe := x.exchange(raw, with); oe == nil || oe.Code != "invalid_dpop_proof" {
		t.Fatalf("la repetición en otra réplica debe rechazarse: %v", oe)
	}
}

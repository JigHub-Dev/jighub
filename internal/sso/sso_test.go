package sso_test

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"jighub/internal/social"
	"jighub/internal/sso"
	"jighub/internal/sso/ssotest"
)

const redirect = "http://localhost:8080/sso/acme/callback"

func cfg(p *ssotest.Provider) sso.Config {
	return sso.Config{Issuer: p.Issuer(), ClientID: p.ClientID, ClientSecret: p.Secret}
}

// entrar hace la ceremonia completa y devuelve lo que dio Exchange.
func entrar(t *testing.T, c *sso.Client, p *ssotest.Provider, st social.State) (sso.Claims, error) {
	t.Helper()
	auth, err := c.AuthURL(context.Background(), cfg(p), redirect, st)
	if err != nil {
		t.Fatal(err)
	}
	back := p.Authorize(t, auth)
	i := strings.Index(back, "code=")
	code := back[i+5 : strings.Index(back, "&")]
	return c.Exchange(context.Background(), cfg(p), redirect, code, st)
}

func TestEntradaCompleta(t *testing.T) {
	p := ssotest.New(t)
	p.Claims["amr"] = []string{"pwd", "mfa"}
	c := sso.NewClient(true)
	cl, err := entrar(t, c, p, social.NewState())
	if err != nil {
		t.Fatal(err)
	}
	if cl.Subject != "sujeto-1" || cl.Email != "ana@empresa.test" || cl.EmailVerified == nil || !*cl.EmailVerified || cl.Issuer != p.Issuer() {
		t.Fatalf("claims: %+v", cl)
	}
	if !sso.HasAMR(cl.AMR, []string{"mfa", "hwk"}) || sso.HasAMR(cl.AMR, []string{"hwk"}) {
		t.Fatalf("amr: %v", cl.AMR)
	}
}

func TestRechazos(t *testing.T) {
	cases := map[string]struct {
		setup func(p *ssotest.Provider)
		want  string
	}{
		"audiencia mala": {func(p *ssotest.Provider) { p.Tamper = func(c jwt.MapClaims) { c["aud"] = "otra-app" } }, "id_token no es válido"},
		"emisor malo":    {func(p *ssotest.Provider) { p.Tamper = func(c jwt.MapClaims) { c["iss"] = "https://otro.example" } }, "id_token no es válido"},
		"vencido":        {func(p *ssotest.Provider) { p.Tamper = func(c jwt.MapClaims) { c["exp"] = 1 } }, "id_token no es válido"},
		"nonce malo":     {func(p *ssotest.Provider) { p.WrongNonce = true }, "nonce"},
		"varias audiencias sin azp": {func(p *ssotest.Provider) {
			p.Tamper = func(c jwt.MapClaims) { c["aud"] = []string{p.ClientID, "otra-app"} }
		}, "azp"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := ssotest.New(t)
			tc.setup(p)
			_, err := entrar(t, sso.NewClient(true), p, social.NewState())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, se esperaba %q", err, tc.want)
			}
		})
	}
}

func TestPKCEYCodigoDeUnSoloUso(t *testing.T) {
	p := ssotest.New(t)
	c := sso.NewClient(true)
	st := social.NewState()
	auth, _ := c.AuthURL(context.Background(), cfg(p), redirect, st)
	back := p.Authorize(t, auth)
	code := back[strings.Index(back, "code=")+5 : strings.Index(back, "&")]
	bad := st
	bad.Verifier = social.NewState().Verifier
	if _, err := c.Exchange(context.Background(), cfg(p), redirect, code, bad); err == nil {
		t.Fatal("con otro verificador PKCE el proveedor debe rechazar")
	}
	if _, err := c.Exchange(context.Background(), cfg(p), redirect, code, st); err == nil {
		t.Fatal("el código ya se gastó")
	}
}

func TestSecretoMalo(t *testing.T) {
	p := ssotest.New(t)
	c := sso.NewClient(true)
	st := social.NewState()
	auth, _ := c.AuthURL(context.Background(), cfg(p), redirect, st)
	back := p.Authorize(t, auth)
	code := back[strings.Index(back, "code=")+5 : strings.Index(back, "&")]
	bad := cfg(p)
	bad.ClientSecret = "otro"
	if _, err := c.Exchange(context.Background(), bad, redirect, code, st); err == nil {
		t.Fatal("secreto equivocado")
	}
}

func TestProbe(t *testing.T) {
	p := ssotest.New(t)
	d, err := sso.NewClient(true).Probe(context.Background(), p.Issuer())
	if err != nil {
		t.Fatal(err)
	}
	if d.Issuer != p.Issuer() || !d.PKCE || !d.ScopesOK || d.TokenEndpoint == "" || d.JWKSURL == "" {
		t.Fatalf("descubrimiento: %+v", d)
	}
}

func TestEmisorRechazado(t *testing.T) {
	pub := sso.NewClient(false)
	for _, bad := range []string{"http://idp.example.com", "https://localhost", "https://127.0.0.1:8443", "https://10.0.0.5", "https://169.254.169.254/latest",
		"https://usuario:clave@idp.example.com", "https://idp.example.com/?x=1", "https://idp.example.com/#f", "ftp://idp.example.com", "https://intranet.internal", ""} {
		if err := pub.CheckIssuer(bad); err == nil {
			t.Errorf("%q debería rechazarse", bad)
		}
	}
	if err := pub.CheckIssuer("https://login.example.com/oauth2/default"); err != nil {
		t.Errorf("un https público vale: %v", err)
	}
	if err := sso.NewClient(true).CheckIssuer("http://127.0.0.1:9000/realms/x"); err != nil {
		t.Errorf("con redes privadas permitidas vale: %v", err)
	}
	// Aunque el emisor pase la comprobación de texto, una conexión a una red privada se corta al marcar.
	p := ssotest.New(t)
	if _, err := pub.Probe(context.Background(), p.Issuer()); err == nil {
		t.Error("el servidor de prueba está en 127.0.0.1: el cliente público no debe conectar")
	}
}

type dnsFalso map[string][]string

func (d dnsFalso) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := d[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestVerificacionDeDominio(t *testing.T) {
	tok := sso.NewToken()
	if len(tok) < 20 || tok != strings.ToLower(tok) {
		t.Fatalf("token: %q", tok)
	}
	ctx := context.Background()
	host := sso.ChallengeHost("empresa.com")
	if host != "_jighub-challenge.empresa.com" {
		t.Fatal(host)
	}
	if ok, err := sso.CheckDomain(ctx, dnsFalso{}, "empresa.com", tok); ok || err != nil {
		t.Fatalf("sin registro: %v %v", ok, err)
	}
	if ok, _ := sso.CheckDomain(ctx, dnsFalso{host: {"v=spf1 -all", "jighub-verification=otro"}}, "empresa.com", tok); ok {
		t.Fatal("otro token no vale")
	}
	if ok, err := sso.CheckDomain(ctx, dnsFalso{host: {"v=spf1 -all", " " + sso.ChallengeValue(tok) + " "}}, "empresa.com", tok); !ok || err != nil {
		t.Fatalf("con el token vale: %v %v", ok, err)
	}
}

func TestDominios(t *testing.T) {
	for in, want := range map[string]string{"Empresa.COM": "empresa.com", "@empresa.com": "empresa.com", "empresa.com.": "empresa.com", "  eu.empresa.co.uk ": "eu.empresa.co.uk"} {
		if got, err := sso.NormalizeDomain(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "empresa", "http://empresa.com", "empresa.com/x", "a b.com", "-x.com", "1.2.3.4", "empresa..com"} {
		if _, err := sso.NormalizeDomain(bad); err == nil {
			t.Errorf("%q debería rechazarse", bad)
		}
	}
	if d, err := sso.DomainOf("Ana@Empresa.com"); err != nil || d != "empresa.com" {
		t.Errorf("DomainOf: %q %v", d, err)
	}
	if d, err := sso.DomainOf("empresa.com"); err != nil || d != "empresa.com" {
		t.Errorf("DomainOf sin arroba: %q %v", d, err)
	}
}

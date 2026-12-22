package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/store"
)

// samlConn crea una conexión SAML activa en «acme» con empresa.test verificado (las claves son de relleno: aquí no se firma nada).
func (a *acct) samlConn(t *testing.T, jit bool) store.SsoConnection {
	t.Helper()
	conn := a.sso(t, ssoSetup{Active: true, JIT: jit})
	if _, err := a.q.GetSSOConnectionOfOrg(context.Background(), a.org.ID); err != nil {
		t.Fatal(err)
	}
	// La conexión de a.sso es OIDC; para SAML se borra y se crea la SAML (una por organización).
	if _, err := a.pool.Exec(context.Background(), `DELETE FROM sso_connections WHERE id = $1`, conn.ID); err != nil {
		t.Fatal(err)
	}
	saml, err := a.q.CreateSAMLConnection(context.Background(), store.CreateSAMLConnectionParams{ID: uuid.New(), OrgID: a.org.ID, Name: "Entra de Acme", Issuer: "https://sts.acme.test/entity",
		AllowedDomains: []string{"empresa.test"}, DefaultRole: "reader", JitEnabled: jit, AcceptedAmr: []string{}, SessionHours: 168, SamlSsoUrl: "https://sts.acme.test/sso",
		SamlIdpCerts: []string{"MIIB"}, SamlSpKeySealed: []byte("sellado"), SamlSpCert: "MIIB"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.SetSSOConnectionState(context.Background(), store.SetSSOConnectionStateParams{ID: saml.ID, State: "active"}); err != nil {
		t.Fatal(err)
	}
	saml.State = "active"
	return saml
}

// Una aserción SAML vale una sola vez: el ID se anota hasta que vence y repetirlo es un rechazo.
func TestSAMLUnaAsercionVale1Vez(t *testing.T) {
	a := newAcct(t)
	conn := a.samlConn(t, true)
	ctx := context.Background()
	exp := time.Now().Add(10 * time.Minute)

	if err := a.s.ConsumeSAMLAssertion(ctx, conn, "_a1", exp); err != nil {
		t.Fatalf("la primera vez: %v", err)
	}
	if err := a.s.ConsumeSAMLAssertion(ctx, conn, "_a1", exp); !errors.Is(err, auth.ErrSAMLReplay) {
		t.Fatalf("repetida: %v", err)
	}
	if err := a.s.ConsumeSAMLAssertion(ctx, conn, "_a2", exp); err != nil {
		t.Fatalf("otro ID: %v", err)
	}
	// Una aserción vencida se limpia y su ID deja de ocupar sitio.
	if err := a.s.ConsumeSAMLAssertion(ctx, conn, "_vieja", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := a.s.ConsumeSAMLAssertion(ctx, conn, "_a3", exp); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM sso_saml_assertions WHERE assertion_id = '_vieja'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("lo vencido se purga: %d %v", n, err)
	}
}

// El alta al primer acceso, el dominio verificado y la identidad de la conexión funcionan igual con una conexión SAML.
func TestSAMLAltaYDominios(t *testing.T) {
	a := newAcct(t)
	conn := a.samlConn(t, true)
	cl := claims("nuevo@empresa.test", "nuevo@empresa.test")
	cl.Issuer, cl.EmailVerified = conn.Issuer, nil // SAML no trae «email_verified»: vale el dominio verificado y la firma

	out, err := a.loginSSO(conn, cl)
	if err != nil || !out.Created {
		t.Fatalf("alta: %+v %v", out, err)
	}
	if again, err := a.loginSSO(conn, cl); err != nil || again.Created || again.User.ID != out.User.ID {
		t.Fatalf("segunda entrada: %+v %v", again, err)
	}
	// Un correo de un dominio que la conexión no admite no entra.
	bad := claims("otro@otra.test", "otro@otra.test")
	bad.Issuer, bad.EmailVerified = conn.Issuer, nil
	if _, err := a.loginSSO(conn, bad); !errors.Is(err, auth.ErrSSODomain) {
		t.Fatalf("dominio ajeno: %v", err)
	}
	// Sin correo no hay forma de saber de qué dominio es.
	none := claims("sin-correo", "")
	none.Issuer, none.EmailVerified = conn.Issuer, nil
	if _, err := a.loginSSO(conn, none); !errors.Is(err, auth.ErrSSONoEmail) {
		t.Fatalf("sin correo: %v", err)
	}
}

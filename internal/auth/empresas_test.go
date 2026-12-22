package auth_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// En la nube una conexión que no puso la administración no sirve, ni a quien ya se había ligado a ella.
func TestSSOEnLaNubeSoloConexionesDeLaAdministracion(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	out, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test"))
	if err != nil {
		t.Fatal(err)
	}
	a.s.EnterpriseAdminOnly = true

	for _, cl := range []string{"sub-1", "sub-2"} {
		_, err := a.loginSSO(conn, claims(cl, "ana@empresa.test"))
		var ae *accounts.Error
		if !errors.As(err, &ae) || ae.Reason != accounts.ReasonEnterpriseClosed {
			t.Errorf("%s: %v", cl, err)
		}
	}

	// «Exigir SSO» con esa conexión no deja fuera a nadie.
	if err := a.q.SetOrgRequireSSO(ctx, store.SetOrgRequireSSOParams{ID: a.org.ID, RequireSso: true}); err != nil {
		t.Fatal(err)
	}
	plain, err := a.s.NewSession(ctx, out.User.ID, auth.Client{UserAgent: "prueba"})
	if err != nil {
		t.Fatal(err)
	}
	cloud := authz.OnlyAdminEnterprise(authz.WithSession(ctx, auth.SessionHash(plain)))
	if b, err := authz.New(a.q).SSOBlocked(cloud, authz.ActorOf(out.User), a.org.ID); err != nil || b {
		t.Errorf("no debe bloquear: %v %v", b, err)
	}

	open := func() (n int) {
		t.Helper()
		if err := a.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE sso_connection_id = $1", conn.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// A quien solo tiene ese SSO no se le quita la sesión abierta; con otra forma de entrar, sí.
	if err := a.s.CloseOrdinarySSO(ctx); err != nil || open() != 1 {
		t.Fatalf("solo SSO: %d %v", open(), err)
	}
	if _, err := a.q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: out.User.ID, Provider: "github", Subject: "77", Login: "ana"}); err != nil {
		t.Fatal(err)
	}
	if err := a.s.CloseOrdinarySSO(ctx); err != nil || open() != 0 {
		t.Fatalf("con otra forma de entrar: %d %v", open(), err)
	}
}

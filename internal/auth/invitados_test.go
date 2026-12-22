package auth_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestInvitacionCorrienteConProveedor(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	// La primera cuenta administra la instalación; «duena» solo es dueña de la organización.
	if _, err := a.s.LoginWithProfile(ctx, gh("1", "jefa"), auth.OAuthData{}, a.opts(auth.SignupInvite)); err != nil {
		t.Fatal(err)
	}
	duena, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "duena", DisplayName: "Dueña"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: duena.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	tok, _, err := a.acc.CreateInvitation(ctx, accounts.Caller{Actor: authz.ActorOf(duena)}, a.org, authz.RoleReader, "")
	if err != nil {
		t.Fatal(err)
	}
	inv := auth.OAuthData{Invitation: tok}
	opts := a.opts(auth.SignupClosed)
	opts.OnCreate = nil
	if _, err := a.s.LoginWithProfile(ctx, gh("2", "eva"), inv, opts); !errors.Is(err, auth.ErrInviteClosed) {
		t.Fatalf("registro cerrado: %v", err)
	}
	opts.Policy = auth.SignupInvite
	sinVerificar := gh("2", "eva")
	sinVerificar.EmailVerified = false
	if _, err := a.s.LoginWithProfile(ctx, sinVerificar, inv, opts); !errors.Is(err, auth.ErrNeedProvenEmail) {
		t.Fatalf("correo sin verificar: %v", err)
	}
	if out, err := a.s.LoginWithProfile(ctx, gh("2", "eva"), inv, opts); err != nil || !out.Created {
		t.Fatalf("correo verificado: %+v %v", out, err)
	}
}

func TestLimiteDeAltasPorRed(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	for i := range 10 {
		if err := a.s.AllowNewAccount(ctx, fmt.Sprintf("198.51.100.%d", i+1)); err != nil {
			t.Fatalf("alta %d: %v", i+1, err)
		}
	}
	if err := a.s.AllowNewAccount(ctx, "198.51.100.200"); !errors.Is(err, auth.ErrThrottled) {
		t.Fatalf("la red ya gastó las suyas: %v", err)
	}
	if err := a.s.AllowNewAccount(ctx, "203.0.113.9"); err != nil {
		t.Fatalf("otra red no lo paga: %v", err)
	}
}

// Una organización corriente con su propio proveedor: el alta automática respeta el modo de registro, el tope y sus cupos.
func TestAltaPorDirectorioDeUnaOrganizacionCorriente(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{JIT: true, Active: true})
	personas := func() int {
		n, err := a.q.CountPeople(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return int(n)
	}

	a.s.Signup = auth.SignupClosed
	if _, err := a.loginSSO(conn, claims("s1", "uno@empresa.test")); accounts.KindOf(err) != accounts.KindForbidden || personas() != 0 {
		t.Fatalf("registro cerrado: %v, %d cuentas", err, personas())
	}
	a.s.Signup, a.s.MaxAccounts = auth.SignupOpen, 1
	if _, err := a.loginSSO(conn, claims("s1", "uno@empresa.test")); err != nil {
		t.Fatalf("cabe: %v", err)
	}
	if _, err := a.loginSSO(conn, claims("s2", "dos@empresa.test")); accounts.KindOf(err) != accounts.KindForbidden || personas() != 1 {
		t.Fatalf("tope: %v, %d cuentas", err, personas())
	}

	// Cinco por hora desde una IP y veinte al día por organización, lleguen de donde lleguen.
	a.s.MaxAccounts = 0
	creadas := 0
	for i := range 40 {
		err := a.s.DirectoryAccount(ctx, a.q, a.org.ID, nil, fmt.Sprintf("10.%d.0.1", i))
		if err == nil {
			creadas++
		} else if accounts.KindOf(err) != accounts.KindRate {
			t.Fatalf("intento %d: %v", i, err)
		}
	}
	if creadas != 19 { // una ya la gastó la cuenta creada arriba
		t.Fatalf("cupo diario de la organización: %d", creadas)
	}
}

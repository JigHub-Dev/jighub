package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/auth"
)

// La web marca sus entradas con GitHub y Google para que no puedan crear la primera cuenta de una instalación.
func TestPrimeraCuentaNoPorProveedor(t *testing.T) {
	for _, policy := range []string{auth.SignupOpen, auth.SignupInvite, auth.SignupClosed} {
		t.Run(policy, func(t *testing.T) {
			a := newAcct(t)
			o := a.opts(policy)
			o.NoFirst = true
			if _, err := a.s.LoginWithProfile(context.Background(), gh("1", "intruso"), auth.OAuthData{}, o); !errors.Is(err, auth.ErrNeedOwner) {
				t.Fatalf("un desconocido no estrena la instalación: %v", err)
			}
			if open, err := a.s.SetupOpen(context.Background()); err != nil || !open {
				t.Fatalf("la instalación sigue sin dueño: %v %v", open, err)
			}
		})
	}
}

func TestNombresParecidos(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	first, err := a.s.LoginWithProfile(ctx, gh("1", "maria-lopez"), auth.OAuthData{}, a.opts(auth.SignupOpen))
	if err != nil || first.User.Handle != "maria-lopez" {
		t.Fatalf("%v %v", first.User.Handle, err)
	}
	// Otra persona con un nombre que se confunde con el primero recibe uno distinto.
	for i, login := range []string{"MariaLopez", "rnaria-1opez", "admin"} {
		out, err := a.s.LoginWithProfile(ctx, gh("x"+login, login), auth.OAuthData{}, a.opts(auth.SignupOpen))
		if err != nil {
			t.Fatal(err)
		}
		if s := accounts.Skeleton(out.User.Handle); s == accounts.Skeleton("maria-lopez") || s == accounts.Skeleton("admin") {
			t.Errorf("caso %d: %q se confunde", i, out.User.Handle)
		}
	}
	// La función de la base hace lo mismo que la de Go.
	for _, name := range []string{"Maria-Lopez", "rn-vv-0-1-i-5", "r-n", "jighub", "a5-cii", "vvv", "rrn"} {
		var sql string
		if err := a.pool.QueryRow(ctx, `SELECT jighub_esqueleto($1)`, name).Scan(&sql); err != nil || sql != accounts.Skeleton(name) {
			t.Errorf("%q: base %q, Go %q (%v)", name, sql, accounts.Skeleton(name), err)
		}
	}
}

func TestCorreos(t *testing.T) {
	if got, err := auth.NormalizeEmail("  Ana.Ruiz@Example.COM "); err != nil || got != "ana.ruiz@example.com" {
		t.Fatalf("%q %v", got, err)
	}
	for _, bad := range []string{"", "ana", "ana@localhost", "Ana <ana@example.com>", "a@b.com, c@d.com", "a@example.com\nBcc: x@y.com", strings.Repeat("a", 260) + "@example.com"} {
		if got, err := auth.NormalizeEmail(bad); err == nil {
			t.Errorf("%q se aceptó como %q", bad, got)
		}
	}
	for email, want := range map[string]bool{"a@mailinator.com": true, "a@x.guerrillamail.com": true, "a@gmail.com": false, "a@propio.test": true, "a@notmailinator.com": false} {
		if got := auth.DisposableEmail(email, []string{"propio.test"}); got != want {
			t.Errorf("%s: %v", email, got)
		}
	}
}

package auth_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
)

func viendo(l idioma.Lengua) context.Context { return idioma.ConPeticion(context.Background(), l) }

func (a *acct) idiomaDe(t *testing.T, id uuid.UUID) string {
	t.Helper()
	u, err := a.q.GetUser(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u.Language
}

// Toda alta hecha desde una petición guarda el idioma que la persona estaba viendo; volver a entrar no lo cambia.
func TestLaCuentaNuevaRecuerdaSuIdioma(t *testing.T) {
	a := newAcct(t)
	want := func(via string, u store.User, l idioma.Lengua) {
		t.Helper()
		if got := a.idiomaDe(t, u.ID); got != string(l) || u.Language != string(l) {
			t.Errorf("%s: guardado %q, devuelto %q, se esperaba %q", via, got, u.Language, l)
		}
	}

	dev := newAuthenticator(t)
	cer, creation, err := a.s.BeginRegistration(viendo(idioma.ES), "carmen", "Carmen")
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := a.s.FinishRegistration(viendo(idioma.ES), cer, dev.create(t, creation.Response.Challenge.String()), auth.Client{UserAgent: "prueba"})
	if err != nil {
		t.Fatal(err)
	}
	want("el dueño", owner, idioma.ES)

	if err := a.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	tok, _, err := a.acc.CreateInvitation(context.Background(), accounts.Caller{Actor: authz.ActorOf(owner)}, a.org, authz.RoleReader, "")
	if err != nil {
		t.Fatal(err)
	}
	dev = newAuthenticator(t)
	cer, creation, err = a.s.BeginInvitedRegistration(viendo(idioma.EN), tok, "ana", "Ana", uuid.Nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ana, _, err := a.s.FinishInvitedRegistration(viendo(idioma.EN), cer, dev.create(t, creation.Response.Challenge.String()), auth.Client{UserAgent: "prueba"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want("con invitación y passkey", ana, idioma.EN)

	open := a.opts(auth.SignupOpen)
	open.OnCreate = nil
	beto, err := a.s.LoginWithProfile(viendo(idioma.ES), gh("2", "beto"), auth.OAuthData{}, open)
	if err != nil {
		t.Fatal(err)
	}
	want("con proveedor", beto.User, idioma.ES)
	if _, err := a.s.LoginWithProfile(viendo(idioma.EN), gh("2", "beto"), auth.OAuthData{}, open); err != nil {
		t.Fatal(err)
	}
	want("volver a entrar", beto.User, idioma.ES)

	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	in := auth.SSOLogin{Connection: conn, Claims: claims("sub-1", "eva@empresa.test"), Client: auth.Client{UserAgent: "prueba"}}
	eva, err := a.s.LoginWithSSO(viendo(idioma.ES), in)
	if err != nil {
		t.Fatal(err)
	}
	want("SSO al primer acceso", eva.User, idioma.ES)
	if _, err := a.s.LoginWithSSO(viendo(idioma.EN), in); err != nil {
		t.Fatal(err)
	}
	want("SSO al volver", eva.User, idioma.ES)
}

// Sin petición no hay nadie mirando: la cuenta queda sin elegir y entrar después no la rellena.
func TestLaCuentaDeLaTerminalQuedaSinIdioma(t *testing.T) {
	s := newService(t)
	u, err := s.CreateOwner(context.Background(), "ana", "", ownerOrg)
	if err != nil {
		t.Fatal(err)
	}
	if u.Language != "" {
		t.Fatalf("idioma sin petición: %q", u.Language)
	}
}

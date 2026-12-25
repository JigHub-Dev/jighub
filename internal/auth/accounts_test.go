package auth_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/social"
	"jighub/internal/store"
)

type acct struct {
	pool *pgxpool.Pool
	q    *store.Queries
	s    *auth.Service
	acc  *accounts.Service
	org  store.Organization
}

func newAcct(t *testing.T) *acct {
	t.Helper()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	s, err := auth.New(pool, q, base, false)
	if err != nil {
		t.Fatal(err)
	}
	s.Signup = auth.SignupInvite
	org, err := q.CreateOrg(context.Background(), store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	return &acct{pool: pool, q: q, s: s, acc: accounts.New(pool, authz.New(q)), org: org}
}

func gh(id, login string) social.Profile {
	return social.Profile{Provider: "github", Subject: id, Login: login, Name: "Persona " + login, Email: login + "@example.com", EmailVerified: true, AvatarURL: "https://avatars.example/" + login}
}

// onCreate imita lo que hace el servidor: el primero es dueño de la organización; los demás, lectores.
func (a *acct) onCreate(ctx context.Context, q *store.Queries, u store.User, first bool) error {
	role := "reader"
	if first {
		role = "owner"
	}
	return q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: u.ID, Role: role})
}

func (a *acct) opts(policy string) auth.SocialOptions {
	return auth.SocialOptions{Policy: policy, UserAgent: "prueba", IP: "203.0.113.1", OnCreate: a.onCreate}
}

func TestEntradaSocial(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()

	// El primer usuario de la instalación se crea solo y es el administrador.
	first, err := a.s.LoginWithProfile(ctx, gh("1", "Ana-Dev"), auth.OAuthData{}, a.opts(auth.SignupInvite))
	if err != nil {
		t.Fatal(err)
	}
	if !first.Created || first.User.Handle != "ana-dev" || !first.User.IsInstanceAdmin || first.Token == "" {
		t.Fatalf("primer usuario: %+v", first)
	}
	if u, err := a.s.UserFor(ctx, first.Token); err != nil || u.ID != first.User.ID {
		t.Fatalf("la sesión vale: %v", err)
	}
	if first.User.Email == nil || *first.User.Email != "Ana-Dev@example.com" && *first.User.Email != "ana-dev@example.com" {
		t.Fatalf("correo verificado guardado: %v", first.User.Email)
	}
	if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: first.User.ID}); role != "owner" {
		t.Fatalf("el primero es dueño de la org: %q", role)
	}
	// La misma identidad vuelve a entrar sin crear nada.
	again, err := a.s.LoginWithProfile(ctx, gh("1", "ana-renombrada"), auth.OAuthData{}, a.opts(auth.SignupInvite))
	if err != nil || again.Created || again.User.ID != first.User.ID {
		t.Fatalf("reingreso: %+v %v", again, err)
	}
	// Alguien nuevo sin invitación no entra con la política por invitación ni con la cerrada.
	for _, pol := range []string{auth.SignupInvite, auth.SignupClosed} {
		if _, err := a.s.LoginWithProfile(ctx, gh("2", "beto"), auth.OAuthData{}, a.opts(pol)); !errors.Is(err, auth.ErrSignupClosed) {
			t.Fatalf("política %s sin invitación: %v", pol, err)
		}
	}
	// Con invitación entra y queda en la organización con el rol de la invitación.
	caller := accounts.Caller{Actor: authz.ActorOf(first.User), IP: "203.0.113.1"}
	tok, inv, err := a.acc.CreateInvitation(ctx, caller, a.org, authz.RoleContributor, "")
	if err != nil {
		t.Fatal(err)
	}
	opts := a.opts(auth.SignupInvite)
	opts.OnCreate = nil // la invitación ya trae su propio rol
	beto, err := a.s.LoginWithProfile(ctx, gh("2", "beto"), auth.OAuthData{Invitation: tok}, opts)
	if err != nil || !beto.Created || beto.User.IsInstanceAdmin {
		t.Fatalf("con invitación: %+v %v", beto, err)
	}
	// Crear la cuenta no acepta nada: el enlace queda suyo y nadie más lo ve.
	if role, err := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: beto.User.ID}); err == nil {
		t.Fatalf("crear la cuenta no suma a la organización: %q", role)
	}
	if _, err := a.acc.LookupInvitation(ctx, tok, uuid.Nil); err == nil {
		t.Fatal("tomada por una cuenta, para las demás no existe")
	}
	if _, err := a.acc.AcceptInvitation(ctx, accounts.Caller{Actor: authz.ActorOf(beto.User)}, tok); err != nil {
		t.Fatal(err)
	}
	if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: beto.User.ID}); role != "contributor" {
		t.Fatalf("rol de la invitación: %q", role)
	}
	_ = inv
	// Reusar la invitación con otra identidad falla.
	if _, err := a.s.LoginWithProfile(ctx, gh("3", "carla"), auth.OAuthData{Invitation: tok}, opts); err == nil {
		t.Fatal("una invitación usada no vuelve a servir")
	}
	// Política abierta: cualquiera crea cuenta, sin organización. Nombres repetidos o reservados se desambiguan.
	open := a.opts(auth.SignupOpen)
	open.OnCreate = nil
	c1, err := a.s.LoginWithProfile(ctx, gh("10", "Beto"), auth.OAuthData{}, open)
	if err != nil || c1.User.Handle != "beto-2" {
		t.Fatalf("nombre repetido: %+v %v", c1.User.Handle, err)
	}
	c2, err := a.s.LoginWithProfile(ctx, gh("11", "admin"), auth.OAuthData{}, open)
	if err != nil || c2.User.Handle != "usuario" { // «admin-2» también se haría pasar por la administración
		t.Fatalf("nombre reservado: %+v %v", c2.User.Handle, err)
	}
	c3, err := a.s.LoginWithProfile(ctx, social.Profile{Provider: "google", Subject: "g1", Login: "_.", Name: "X"}, auth.OAuthData{}, open)
	if err != nil || c3.User.Handle != "usuario-2" {
		t.Fatalf("nombre vacío tras limpiar: %+v %v", c3.User.Handle, err)
	}
	// Una cuenta desactivada no entra.
	if err := a.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: c1.User.ID, DisabledAt: nowTS()}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.LoginWithProfile(ctx, gh("10", "Beto"), auth.OAuthData{}, open); !errors.Is(err, auth.ErrAccountDisabled) {
		t.Fatalf("cuenta desactivada: %v", err)
	}
}

func TestVincularYDesvincular(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana, _ := a.s.LoginWithProfile(ctx, gh("1", "ana"), auth.OAuthData{}, a.opts(auth.SignupInvite))
	// Vincular Google a la cuenta de Ana.
	g := social.Profile{Provider: "google", Subject: "g-ana", Login: "ana", Name: "Ana", Email: "ana@gmail.com", EmailVerified: true}
	res, err := a.s.LoginWithProfile(ctx, g, auth.OAuthData{LinkUser: &ana.User.ID}, a.opts(auth.SignupClosed))
	if err != nil || !res.Linked || res.Token != "" {
		t.Fatalf("vincular: %+v %v", res, err)
	}
	ids, _ := a.q.ListIdentities(ctx, ana.User.ID)
	if len(ids) != 2 {
		t.Fatalf("dos formas de entrar: %d", len(ids))
	}
	// Ahora entrar con Google lleva a la misma cuenta.
	back, err := a.s.LoginWithProfile(ctx, g, auth.OAuthData{}, a.opts(auth.SignupClosed))
	if err != nil || back.User.ID != ana.User.ID {
		t.Fatalf("entrar con Google: %+v %v", back, err)
	}
	// Vincular dos veces lo mismo es inofensivo.
	if res, err := a.s.LoginWithProfile(ctx, g, auth.OAuthData{LinkUser: &ana.User.ID}, a.opts(auth.SignupClosed)); err != nil || !res.Linked {
		t.Fatalf("revincular: %v", err)
	}
	// La identidad de Ana no se puede vincular a otra cuenta.
	open := a.opts(auth.SignupOpen)
	open.OnCreate = nil
	beto, _ := a.s.LoginWithProfile(ctx, gh("2", "beto"), auth.OAuthData{}, open)
	if _, err := a.s.LoginWithProfile(ctx, g, auth.OAuthData{LinkUser: &beto.User.ID}, open); !errors.Is(err, auth.ErrIdentityTaken) {
		t.Fatalf("identidad ajena: %v", err)
	}
	// Desvincular una; la última no.
	if err := a.s.RemoveIdentity(ctx, ana.User.ID, ids[1].ID, "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	last, _ := a.q.ListIdentities(ctx, ana.User.ID)
	if err := a.s.RemoveIdentity(ctx, ana.User.ID, last[0].ID, "1.1.1.1"); !errors.Is(err, auth.ErrLastSignInMethod) {
		t.Fatalf("la última forma de entrar no se quita: %v", err)
	}
	if err := a.s.RemoveIdentity(ctx, beto.User.ID, uuid.New(), ""); err == nil {
		t.Fatal("una identidad inexistente (o ajena) no se quita")
	}
}

func TestCeremoniaOAuth(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	st := social.NewState()
	id, err := a.s.BeginOAuth(ctx, auth.OAuthData{Provider: "github", State: st.State, Nonce: st.Nonce, Verifier: st.Verifier, Invitation: "jh_inv_x"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := a.s.TakeOAuth(ctx, id)
	// El secreto del enlace no se guarda: solo sus resúmenes.
	if err != nil || d.State != st.State || d.Verifier != st.Verifier || d.Invitation != "" || !d.Invited() {
		t.Fatalf("ceremonia: %+v %v", d, err)
	}
	if _, err := a.s.TakeOAuth(ctx, id); err == nil {
		t.Fatal("la ceremonia se gasta")
	}
}

func TestAltaConInvitacionYPasskeys(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ownerDev := newAuthenticator(t)
	cer, creation, _ := a.s.BeginRegistration(ctx, "carmen", "Carmen")
	owner, _, err := a.s.FinishRegistration(ctx, cer, ownerDev.create(t, creation.Response.Challenge.String()), auth.Client{UserAgent: "prueba"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	caller := accounts.Caller{Actor: authz.ActorOf(owner)}
	tok, _, err := a.acc.CreateInvitation(ctx, caller, a.org, authz.RoleMaintainer, "para Ana")
	if err != nil {
		t.Fatal(err)
	}
	// Nombre inválido, repetido o invitación inventada.
	for _, tc := range []struct{ tok, handle string }{{tok, "A"}, {tok, "carmen"}, {tok, "static"}, {"jh_inv_" + "x", "ana"}} {
		if _, _, err := a.s.BeginInvitedRegistration(ctx, tc.tok, tc.handle, "X", uuid.Nil, ""); err == nil {
			t.Errorf("%q/%q debería fallar", tc.tok[:min(8, len(tc.tok))], tc.handle)
		}
	}
	dev := newAuthenticator(t)
	cer, creation, err = a.s.BeginInvitedRegistration(ctx, tok, "ana", "Ana", uuid.Nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ana, session, err := a.s.FinishInvitedRegistration(ctx, cer, dev.create(t, creation.Response.Challenge.String()), auth.Client{UserAgent: "prueba", IP: "203.0.113.2"}, nil)
	if err != nil {
		t.Fatalf("alta con invitación: %v", err)
	}
	if !bytes.Equal(userHandleOf(t, creation), ana.ID[:]) {
		t.Fatalf("la passkey de Ana se creó con otro identificador de usuario que su cuenta: no podría entrar sin escribir usuario")
	}
	if session == "" || ana.IsInstanceAdmin {
		t.Fatalf("sesión %q, admin %v", session, ana.IsInstanceAdmin)
	}
	if role, err := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: ana.ID}); err == nil {
		t.Fatalf("crear la cuenta no suma a la organización: %q", role)
	}
	if _, err := a.acc.AcceptInvitation(ctx, accounts.Caller{Actor: authz.ActorOf(ana)}, tok); err != nil {
		t.Fatal(err)
	}
	if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: ana.ID}); role != "maintainer" {
		t.Fatalf("rol %q", role)
	}
	if _, _, err := a.s.BeginInvitedRegistration(ctx, tok, "otra", "Otra", uuid.Nil, ""); err == nil {
		t.Fatal("la invitación ya se usó")
	}
	// Ana entra con su passkey.
	cer, assertion, _ := a.s.BeginLogin(ctx)
	if u, _, err := a.s.FinishLogin(ctx, cer, dev.get(t, assertion.Response.Challenge.String(), userHandleOf(t, creation), false), auth.Client{UserAgent: "prueba"}); err != nil || u.ID != ana.ID {
		t.Fatalf("Ana entra con su passkey: %v", err)
	}

	// Ana añade una segunda passkey, y puede quitar la primera porque ya tiene otra.
	second := newAuthenticator(t)
	cer, creation, err = a.s.BeginAddPasskey(ctx, ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(creation.Response.CredentialExcludeList) != 1 {
		t.Fatalf("debe excluir la passkey que ya tiene: %d", len(creation.Response.CredentialExcludeList))
	}
	if err := a.s.FinishAddPasskey(ctx, cer, owner.ID, "Mi llave", "", second.create(t, creation.Response.Challenge.String())); err == nil {
		t.Fatal("la ceremonia de Ana no la termina otra persona")
	}
	cer, creation, _ = a.s.BeginAddPasskey(ctx, ana.ID)
	if err := a.s.FinishAddPasskey(ctx, cer, ana.ID, "Mi llave", "203.0.113.2", second.create(t, creation.Response.Challenge.String())); err != nil {
		t.Fatalf("añadir passkey: %v", err)
	}
	creds, _ := a.q.ListCredentials(ctx, ana.ID)
	if len(creds) != 2 || creds[1].Name != "Mi llave" {
		t.Fatalf("dos passkeys: %+v", creds)
	}
	if err := a.s.RemovePasskey(ctx, owner.ID, creds[0].CredentialID, ""); err == nil {
		t.Fatal("no se quita la passkey de otra persona")
	}
	if err := a.s.RemovePasskey(ctx, ana.ID, creds[0].CredentialID, "203.0.113.2"); err != nil {
		t.Fatal(err)
	}
	if err := a.s.RemovePasskey(ctx, ana.ID, creds[1].CredentialID, ""); !errors.Is(err, auth.ErrLastSignInMethod) {
		t.Fatalf("la última no se quita: %v", err)
	}
}

func nowTS() pgtype.Timestamptz { return pgtype.Timestamptz{Time: time.Now(), Valid: true} }

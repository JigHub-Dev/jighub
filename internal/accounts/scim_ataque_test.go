package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/sso"
	"jighub/internal/store"
)

func (e *env) verificar(t *testing.T, org store.Organization, domain string) {
	t.Helper()
	ctx := context.Background()
	if done, err := e.q.ListVerifiedOrgDomains(ctx, org.ID); err != nil {
		t.Fatal(err)
	} else if len(done) > 0 {
		return
	}
	row, err := e.q.CreateOrgDomain(ctx, store.CreateOrgDomainParams{OrgID: org.ID, Domain: domain, Token: sso.NewToken()})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := e.q.VerifyOrgDomain(ctx, row.ID); err != nil || n != 1 {
		t.Fatalf("verificar %s: %d %v", domain, n, err)
	}
}

// scimCorriente es el token de una dueña cualquiera, autenticado tal cual.
func (e *env) scimCorriente(t *testing.T) accounts.ScimPrincipal {
	t.Helper()
	ctx := context.Background()
	raw, _, err := e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "Mío", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.ScimAuthenticate(ctx, e.org.Slug, raw, "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	if p.Admin {
		t.Fatal("la dueña de una organización no administra la instalación")
	}
	return p
}

func TestScimAtaqueEnlazarYCortarCuentasAjenas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.scimCorriente(t)

	victima := e.newUser(t, "victima")
	email := "victima@correo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: victima.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	antes := e.count(t, "SELECT count(*) FROM users")
	_, ajena := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr(email)})
	wantKind(t, ajena, accounts.KindForbidden, "enlazar la cuenta de otra persona")
	_, nadie := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("nadie@correo.test")})
	wantKind(t, nadie, accounts.KindForbidden, "crear con un dominio sin verificar")
	if ajena == nil || nadie == nil || ajena.Error() != nadie.Error() {
		t.Errorf("la respuesta no debe decir si la cuenta existe: %v / %v", ajena, nadie)
	}
	if e.memberRole(t, e.org, victima.ID) != "" || e.count(t, "SELECT count(*) FROM users") != antes {
		t.Error("ni se enlaza ni se crea")
	}

	// Aunque llegue a ser miembro (la dueña la añade por su nombre), la baja solo la saca de la organización.
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, victima.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	session, free, _ := e.sesionYTokens(t, victima, e.proj)
	got, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr(email), Active: ptr(false)})
	if err != nil || got.Active {
		t.Fatalf("baja de un miembro: %+v %v", got, err)
	}
	if e.memberRole(t, e.org, victima.ID) != "" {
		t.Error("sale de la organización")
	}
	if !e.sessionAlive(t, session) || e.tokenRevoked(t, free.ID) {
		t.Error("sus sesiones y tokens no son de la organización: no se tocan")
	}
	// Y no puede volver a sumarla sin que acepte.
	_, err = e.svc.ScimUpdateUser(ctx, p, victima.ID, accounts.ScimUserInput{Active: ptr(true)})
	wantKind(t, err, accounts.KindForbidden, "volver a sumar una cuenta ajena")
}

func TestScimAtaqueCrearCuentasSinFreno(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.verificar(t, e.org, "acme.test")
	p := e.scimCorriente(t)
	antes := e.count(t, "SELECT count(*) FROM users")
	alta := func(userName string, active bool) error {
		_, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &userName, Active: &active})
		return err
	}

	wantKind(t, alta("uno@acme.test", true), accounts.KindForbidden, "sin quien lo decida, no se crea")
	preguntas := 0
	e.svc.NewDirectoryAccount = func(context.Context, store.Querier, uuid.UUID, *uuid.UUID, string) error {
		preguntas++
		return &accounts.Error{Kind: accounts.KindForbidden, Msg: "registro cerrado"}
	}
	wantKind(t, alta("dos@acme.test", true), accounts.KindForbidden, "registro cerrado o tope")
	wantKind(t, alta("tres@acme.test", false), accounts.KindForbidden, "cuenta desactivada desde el principio")
	if preguntas != 1 || e.count(t, "SELECT count(*) FROM users") != antes {
		t.Errorf("no debe quedar ninguna cuenta: %d preguntas", preguntas)
	}
}

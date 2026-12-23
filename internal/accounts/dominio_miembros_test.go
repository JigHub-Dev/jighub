package accounts_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestSoloMiembrosDeDominiosVerificados(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	correo := func(u store.User, address string) {
		t.Helper()
		e.exec(t, "INSERT INTO account_emails (email, user_id) VALUES ($1, $2)", address, u.ID)
	}
	suma := func(handle string) error {
		return e.svc.AddMember(ctx, e.caller(e.owner), e.org, handle, authz.RoleReader)
	}
	nueva := func(h string) store.User {
		t.Helper()
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}

	wantKind(t, e.svc.SetMemberDomain(ctx, e.caller(e.owner), e.org, true), accounts.KindInvalid, "sin dominio verificado no se enciende")
	e.verificar(t, e.org, "acme.test")
	wantKind(t, e.svc.SetMemberDomain(ctx, e.caller(e.maint), e.org, true), accounts.KindForbidden, "un mantenedor no la enciende")
	if err := e.svc.SetMemberDomain(ctx, e.caller(e.owner), e.org, true); err != nil {
		t.Fatal(err)
	}

	// Sin correo, o con uno de otro dominio, no entra; con uno demostrado del dominio, sí.
	if err := suma("fuera"); !errors.Is(err, accounts.ErrMemberDomain) {
		t.Fatalf("sin correo: %v", err)
	}
	correo(e.outsider, "fuera@otra.test")
	if err := suma("fuera"); !errors.Is(err, accounts.ErrMemberDomain) {
		t.Fatalf("con otro dominio: %v", err)
	}
	bot, err := e.svc.CreateAgent(ctx, e.caller(e.outsider), accounts.AgentInput{Handle: "bot-ajeno"})
	if err != nil {
		t.Fatal(err)
	}
	if err := suma(bot.Handle); !errors.Is(err, accounts.ErrMemberDomain) {
		t.Fatalf("el agente de quien no cumple: %v", err)
	}
	// El rechazo no deja nada a medias.
	if _, err := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: e.org.ID, UserID: e.outsider.ID}); err == nil {
		t.Fatal("quedó de miembro pese al rechazo")
	}
	// Como colaboradora externa sí puede: la regla es de miembros.
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	correo(e.outsider, "fuera@acme.test")
	if err := suma("fuera"); err != nil {
		t.Fatal(err)
	}
	if err := suma(bot.Handle); err != nil {
		t.Fatalf("su agente entra con ella: %v", err)
	}

	// Un enlace de invitación tampoco la salta, ni el SSO de otra organización cuenta.
	ajena := nueva("ajena")
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, "INSERT INTO identities (user_id, provider, subject, email, email_verified) VALUES ($1, 'sso:00000000-0000-0000-0000-000000000000', 'x', 'ajena@acme.test', true)", ajena.ID)
	if err := suma("ajena"); !errors.Is(err, accounts.ErrMemberDomain) {
		t.Fatalf("el SSO de otra conexión no demuestra nada aquí: %v", err)
	}

	// Lo de una organización no alcanza a las demás.
	if err := e.svc.AddMember(ctx, e.caller(e.admin), other, "ajena", authz.RoleReader); err != nil {
		t.Fatal(err)
	}

	// No saca a nadie, y los dueños ven quién no cumple.
	st, err := e.svc.MemberDomain(ctx, e.caller(e.owner), e.org)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Required || !contains(st.Outsiders, "mante") || contains(st.Outsiders, "fuera") {
		t.Fatalf("estado: %+v", st)
	}
	if err := e.svc.SetMemberRole(ctx, e.caller(e.owner), e.org, e.maint.ID, authz.RoleContributor); err != nil {
		t.Fatalf("quien ya era miembro cambia de rol: %v", err)
	}
	_, err = e.svc.MemberDomain(ctx, e.caller(ajena), e.org)
	wantKind(t, err, accounts.KindForbidden, "alguien de otra organización no la lee")
	wantKind(t, e.svc.SetMemberDomain(ctx, e.caller(ajena), e.org, false), accounts.KindForbidden, "ni la apaga")

	if err := e.svc.SetMemberDomain(ctx, e.caller(e.owner), e.org, false); err != nil {
		t.Fatal(err)
	}
	if err := suma("ajena"); err != nil {
		t.Fatalf("apagada, entra cualquiera: %v", err)
	}
}

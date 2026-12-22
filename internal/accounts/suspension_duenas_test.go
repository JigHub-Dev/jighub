package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
)

// Dos dueñas suspendidas una tras otra suspenden la organización; levantar a cualquiera la devuelve como estaba.
func TestSuspenderATodasLasDuenasSuspendeLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "dos", "Dos", false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	for _, name := range []string{e.outsider.Handle, e.reader.Handle} {
		must(e.svc.AddMember(ctx, e.caller(e.admin), org, name, authz.RoleOwner))
	}
	must(e.svc.AnswerOwnership(ctx, e.caller(e.outsider), org, true))
	must(e.svc.AnswerOwnership(ctx, e.caller(e.reader), org, true))
	must(e.svc.RemoveMember(ctx, e.caller(e.admin), org, e.admin.ID))
	p, err := e.svc.CreateProject(ctx, e.alta(e.outsider), org, "web", "web", "", "web-dos", authz.VisPublic)
	must(err)

	visibility := func() string {
		t.Helper()
		got, err := e.q.GetProjectByID(ctx, p.ID)
		must(err)
		return got.Visibility
	}
	for _, first := range []string{e.outsider.Handle, e.reader.Handle} {
		_, err = e.svc.Suspend(ctx, e.caller(e.admin), e.outsider.Handle, "spam")
		must(err)
		if v := visibility(); v != authz.VisPublic {
			t.Fatalf("queda una dueña activa: %s", v)
		}
		_, err = e.svc.Suspend(ctx, e.caller(e.admin), e.reader.Handle, "spam")
		must(err)
		if v := visibility(); v != authz.VisPrivate {
			t.Fatalf("sin dueñas activas: %s", v)
		}
		_, err = e.svc.Unsuspend(ctx, e.caller(e.admin), first)
		must(err)
		if v := visibility(); v != authz.VisPublic {
			t.Fatalf("al volver %s: %s", first, v)
		}
		other := e.reader.Handle
		if first == other {
			other = e.outsider.Handle
		}
		_, err = e.svc.Unsuspend(ctx, e.caller(e.admin), other)
		must(err)
	}
}

// Levantar a quien ya estaba desactivada no publica la organización mientras su otra dueña siga suspendida.
func TestLevantarDesactivadaNoPublicaConLaOtraSuspendida(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "dos", "Dos", false)
	must(err)
	for _, name := range []string{e.outsider.Handle, e.reader.Handle} {
		must(e.svc.AddMember(ctx, e.caller(e.admin), org, name, authz.RoleOwner))
	}
	must(e.svc.AnswerOwnership(ctx, e.caller(e.outsider), org, true))
	must(e.svc.AnswerOwnership(ctx, e.caller(e.reader), org, true))
	must(e.svc.RemoveMember(ctx, e.caller(e.admin), org, e.admin.ID))
	p, err := e.svc.CreateProject(ctx, e.alta(e.outsider), org, "web", "web", "", "web-dos", authz.VisPublic)
	must(err)
	visibility := func() string {
		t.Helper()
		got, err := e.q.GetProjectByID(ctx, p.ID)
		must(err)
		return got.Visibility
	}

	_, err = e.svc.Suspend(ctx, e.caller(e.admin), e.reader.Handle, "spam")
	must(err)
	_, err = e.svc.AdminSetDisabled(ctx, e.caller(e.admin), e.outsider.Handle, true)
	must(err)
	_, err = e.svc.Suspend(ctx, e.caller(e.admin), e.outsider.Handle, "spam")
	must(err)
	_, err = e.svc.Unsuspend(ctx, e.caller(e.admin), e.outsider.Handle)
	must(err)
	if v := visibility(); v != authz.VisPrivate {
		t.Fatalf("sin dueñas utilizables: %s", v)
	}
	_, err = e.svc.Unsuspend(ctx, e.caller(e.admin), e.reader.Handle)
	must(err)
	if v := visibility(); v != authz.VisPublic {
		t.Fatalf("al volver la otra: %s", v)
	}
}

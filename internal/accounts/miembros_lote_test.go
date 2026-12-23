package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func (e *env) orgRole(t *testing.T, org, user uuid.UUID) string {
	t.Helper()
	role, err := e.q.GetOrgMemberRole(context.Background(), store.GetOrgMemberRoleParams{OrgID: org, UserID: user})
	if err != nil {
		return ""
	}
	return role
}

func TestCambiarEnBloqueNoTocaDuenosNiUnoMismo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ids := []uuid.UUID{e.owner.ID, e.admin.ID, e.maint.ID, e.reader.ID, e.outsider.ID}
	res, err := e.svc.BulkMemberRole(ctx, e.caller(e.owner), e.org, ids, authz.RoleContributor)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Done) != 2 || e.orgRole(t, e.org.ID, e.maint.ID) != "contributor" || e.orgRole(t, e.org.ID, e.reader.ID) != "contributor" {
		t.Fatalf("los dos que se podían: %+v", res)
	}
	if e.orgRole(t, e.org.ID, e.owner.ID) != "owner" || e.orgRole(t, e.org.ID, e.outsider.ID) != "" {
		t.Fatal("ni el dueño cambia ni quien no era entra")
	}
	_, err = e.svc.BulkMemberRole(ctx, e.caller(e.owner), e.org, ids, authz.RoleOwner)
	wantKind(t, err, accounts.KindInvalid, "en bloque no se nombran dueños")
	res, err = e.svc.BulkRemoveMembers(ctx, e.caller(e.owner), e.org, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Done) != 2 || e.orgRole(t, e.org.ID, e.maint.ID) != "" || e.orgRole(t, e.org.ID, e.owner.ID) != "owner" {
		t.Fatalf("quitar: %+v", res)
	}
}

func TestCambiarEnBloqueNoCruzaOrganizaciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), other, e.outsider.Handle, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	team, err := e.svc.CreateTeam(ctx, e.caller(e.admin), other, "suyos", "Suyos", "")
	if err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{e.outsider.ID}
	// El dueño de acme no es nadie en la otra.
	_, err = e.svc.BulkMemberRole(ctx, e.caller(e.owner), other, ids, authz.RoleReader)
	wantKind(t, err, accounts.KindForbidden, "rol en la ajena")
	_, err = e.svc.BulkRemoveMembers(ctx, e.caller(e.owner), other, ids)
	wantKind(t, err, accounts.KindForbidden, "quitar en la ajena")
	_, err = e.svc.BulkTeamMembers(ctx, e.caller(e.owner), other, team.ID, ids, true)
	wantKind(t, err, accounts.KindForbidden, "equipo de la ajena")
	_, err = e.svc.ExportMembers(ctx, e.caller(e.owner), other, accounts.MemberFilter{})
	wantKind(t, err, accounts.KindForbidden, "lista de la ajena")
	// Desde la suya no llega a gente ni a equipos de la otra.
	_, err = e.svc.BulkRemoveMembers(ctx, e.caller(e.owner), e.org, ids)
	wantKind(t, err, accounts.KindNotFound, "alguien de otra organización")
	_, err = e.svc.BulkTeamMembers(ctx, e.caller(e.owner), e.org, team.ID, []uuid.UUID{e.reader.ID}, true)
	wantKind(t, err, accounts.KindNotFound, "un equipo de otra organización")
	if e.orgRole(t, other.ID, e.outsider.ID) != "contributor" {
		t.Fatal("la otra organización cambió")
	}
}

func TestSumarAEquipoEnBloque(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, "revisores", "Revisores", "")
	if err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{e.maint.ID, e.reader.ID}
	_, err = e.svc.BulkTeamMembers(ctx, e.caller(e.reader), e.org, team.ID, ids, true)
	wantKind(t, err, accounts.KindForbidden, "un lector no suma")
	res, err := e.svc.BulkTeamMembers(ctx, e.caller(e.owner), e.org, team.ID, ids, true)
	if err != nil || len(res.Done) != 2 {
		t.Fatalf("sumar: %v %+v", err, res)
	}
	res, err = e.svc.BulkTeamMembers(ctx, e.caller(e.owner), e.org, team.ID, ids, true)
	if err != nil || len(res.Done) != 0 || len(res.Skipped) != 2 {
		t.Fatalf("repetir no hace nada: %v %+v", err, res)
	}
	res, err = e.svc.BulkTeamMembers(ctx, e.caller(e.owner), e.org, team.ID, ids, false)
	if err != nil || len(res.Done) != 2 {
		t.Fatalf("sacar: %v %+v", err, res)
	}
}

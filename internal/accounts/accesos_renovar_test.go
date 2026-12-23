package accounts_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Lo que se tiene con fecha se puede pedir renovar cuando le faltan menos de 30 días; aceptarlo solo alarga la fecha.
func TestPedirRenovarUnAcceso(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	until := time.Now().Add(60 * 24 * time.Hour)
	if err := e.svc.SetProjectUserRoleUntil(ctx, e.caller(e.owner), e.proj, e.reader.Handle, authz.RoleContributor, &until); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.RequestProjectAccess(ctx, e.caller(e.reader), e.proj, authz.RoleContributor, ""), accounts.KindConflict, "con 60 días por delante")

	until = time.Now().Add(5 * 24 * time.Hour)
	if err := e.svc.SetProjectUserRoleUntil(ctx, e.caller(e.owner), e.proj, e.reader.Handle, authz.RoleContributor, &until); err != nil {
		t.Fatal(err)
	}
	// Quien no ve el proyecto no llega a la renovación ni sabe que existe.
	wantKind(t, e.svc.RequestProjectAccess(ctx, e.caller(e.outsider), e.proj, authz.RoleContributor, ""), accounts.KindNotFound, "de fuera")
	if err := e.svc.RequestProjectAccess(ctx, e.caller(e.reader), e.proj, authz.RoleContributor, "sigo"); err != nil {
		t.Fatal(err)
	}
	rows, err := e.svc.AccessRequests(ctx, e.caller(e.owner), e.proj)
	if err != nil || len(rows) != 1 {
		t.Fatalf("lista: %d %v", len(rows), err)
	}
	renews, err := e.svc.AccessRenewals(ctx, e.caller(e.owner), e.proj)
	if err != nil || renews[rows[0].ID].IsZero() {
		t.Fatalf("no sale como renovación: %v %v", renews, err)
	}
	if _, err := e.svc.AccessRenewals(ctx, e.caller(e.reader), e.proj); err == nil {
		t.Error("quien pide ve la lista")
	}
	wantKind(t, func() error {
		_, err := e.svc.ApproveAccessRequest(ctx, e.caller(e.owner), e.proj, rows[0].ID, "", nil)
		return err
	}(), accounts.KindInvalid, "renovar sin fecha")
	later := time.Now().Add(90 * 24 * time.Hour)
	if _, err := e.svc.ApproveAccessRequest(ctx, e.caller(e.owner), e.proj, rows[0].ID, "", &later); err != nil {
		t.Fatal(err)
	}
	if _, got, ok, err := e.svc.RenewableAccess(ctx, e.proj, e.reader.ID); err != nil || ok {
		t.Errorf("sigue por caducar: %v %v %v", got, ok, err)
	}
	if rows, _ := e.svc.AccessRequests(ctx, e.caller(e.owner), e.proj); len(rows) != 0 {
		t.Error("la petición sigue pendiente")
	}
}

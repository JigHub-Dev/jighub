package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

func TestNadieEsDuenaPorDecisionDeOtro(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	victima := e.newUser(t, "victima")
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, victima.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if got := e.memberRole(t, e.org, victima.ID); got != string(authz.RoleMaintainer) {
		t.Fatalf("entra sin el cargo: %q", got)
	}
	if err := e.svc.SetMemberRole(ctx, e.caller(e.owner), e.org, e.reader.ID, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if got := e.memberRole(t, e.org, e.reader.ID); got != string(authz.RoleReader) {
		t.Fatalf("el cambio de rol tampoco: %q", got)
	}
	wantKind(t, e.svc.AnswerOwnership(ctx, e.caller(e.maint), e.org, true), accounts.KindNotFound, "nadie acepta por otro")

	// Sale en su perfil solo si lo activa; a quien la creó, sí.
	if rows, err := e.q.ListOrgsOnProfile(ctx, victima.ID); err != nil || len(rows) != 0 {
		t.Errorf("no sale en el perfil de quien no lo activó: %v %v", rows, err)
	}
	if rows, err := e.q.ListOrgsOnProfile(ctx, e.admin.ID); err != nil || len(rows) != 1 {
		t.Errorf("la que creó sigue saliendo: %v %v", rows, err)
	}

	if err := e.svc.AnswerOwnership(ctx, e.caller(e.reader), e.org, false); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.AnswerOwnership(ctx, e.caller(e.reader), e.org, true), accounts.KindNotFound, "rechazada no se acepta")

	// Quien propuso deja de ser dueña: su propuesta ya no vale.
	if err := e.svc.SetMemberRole(ctx, e.caller(e.admin), e.org, e.owner.ID, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.AnswerOwnership(ctx, e.caller(victima), e.org, true), accounts.KindConflict, "propuesta de quien ya no puede")
	// Retirarla: cualquier otro rol.
	if err := e.svc.SetMemberRole(ctx, e.caller(e.admin), e.org, victima.ID, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.AnswerOwnership(ctx, e.caller(victima), e.org, true), accounts.KindNotFound, "retirada")

	if err := e.svc.SetMemberRole(ctx, e.caller(e.admin), e.org, victima.ID, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(victima), e.org, true); err != nil {
		t.Fatal(err)
	}
	if got := e.memberRole(t, e.org, victima.ID); got != string(authz.RoleOwner) {
		t.Fatalf("aceptada: %q", got)
	}
}

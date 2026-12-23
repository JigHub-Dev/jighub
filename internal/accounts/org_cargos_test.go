package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Un cargo lo da un dueño con su sesión: ni quien no lo es, ni un token, y solo a quien ya es de la organización.
func TestCargoSoloLoDaUnDuenoConSesion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	conToken := e.caller(e.owner)
	perms := map[authz.Action]bool{}
	for _, a := range append(append([]authz.Action{}, authz.TokenGrantable...), authz.TerminalOnly...) {
		perms[a] = true
	}
	conToken.Actor = conToken.Actor.WithToken(authz.TokenScope{ID: uuid.New(), Permissions: perms})
	for what, c := range map[string]accounts.Caller{"mantenedor": e.caller(e.maint), "lector": e.caller(e.reader), "de fuera": e.caller(e.outsider), "token de la dueña": conToken} {
		err := e.svc.SetOrgDuty(ctx, c, e.org, e.reader.Handle, authz.DutySecurity, true)
		wantKind(t, err, accounts.KindForbidden, what)
	}
	wantKind(t, e.svc.SetOrgDuty(ctx, e.caller(e.owner), e.org, e.outsider.Handle, authz.DutySecurity, true), accounts.KindNotFound, "a alguien de fuera")
	wantKind(t, e.svc.SetOrgDuty(ctx, e.caller(e.owner), e.org, e.reader.Handle, "miembros", true), accounts.KindInvalid, "un cargo que no existe")

	az := authz.New(e.q)
	lee := func() bool {
		return az.Can(ctx, authz.ActorOf(e.reader), authz.OrgAudit, authz.OrgRes(e.org.ID))
	}
	if lee() {
		t.Fatal("sin cargo no lee la auditoría")
	}
	if err := e.svc.SetOrgDuty(ctx, e.caller(e.owner), e.org, e.reader.Handle, authz.DutySecurity, true); err != nil {
		t.Fatal(err)
	}
	if !lee() {
		t.Fatal("con el cargo la lee")
	}
	// Quien tiene el cargo no puede dárselo a nadie.
	wantKind(t, e.svc.SetOrgDuty(ctx, e.caller(e.reader), e.org, e.maint.Handle, authz.DutySecurity, true), accounts.KindForbidden, "quien tiene cargo")
	if err := e.svc.SetOrgDuty(ctx, e.caller(e.owner), e.org, e.reader.Handle, authz.DutySecurity, false); err != nil {
		t.Fatal(err)
	}
	if lee() {
		t.Error("quitado el cargo sigue leyendo")
	}
}

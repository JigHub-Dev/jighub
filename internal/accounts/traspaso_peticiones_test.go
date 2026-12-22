package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// ajena crea una organización donde «dueno» no tiene nada y «recibe» es dueño.
func (e *env) ajena(t *testing.T, slug string) (store.Organization, store.User) {
	t.Helper()
	ctx := context.Background()
	o, err := e.svc.CreateOrg(ctx, e.caller(e.admin), slug, "Ajena", false)
	if err != nil {
		t.Fatal(err)
	}
	u := e.newUser(t, "recibe-"+slug)
	if err := e.svc.AddMember(ctx, e.caller(e.admin), o, u.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(u), o, true); err != nil {
		t.Fatal(err)
	}
	return o, u
}

// visto es lo que quien recibe tiene delante al aceptar.
func (e *env) visto(t *testing.T, u store.User, dest store.Organization, req store.ProjectTransferRequest) accounts.SeenTransfer {
	t.Helper()
	in, err := e.svc.ReadIncomingTransfer(context.Background(), e.caller(u), dest, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	return accounts.SeenTransfer{Visibility: in.Visibility, Kept: in.Kept}
}

func (e *env) porContestar(t *testing.T, u store.User) int {
	t.Helper()
	rows, err := e.q.ListIncomingTransferRequests(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}

func TestTraspasoSePideYNoDaAccesoHastaAceptar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	dest, recibe := e.ajena(t, "ajena")
	owner := e.caller(e.owner)

	_, _, err := e.svc.RequestTransfer(ctx, e.caller(e.maint), e.proj, "ajena", "web")
	wantKind(t, err, accounts.KindForbidden, "pedirlo es del dueño de la organización")
	_, _, err = e.svc.RequestTransfer(ctx, owner, e.proj, "ajena", "otra cosa")
	wantKind(t, err, accounts.KindInvalid, "hay que escribir el nombre")
	_, _, err = e.svc.RequestTransfer(ctx, owner, e.proj, "no-existe", "web")
	wantKind(t, err, accounts.KindNotFound, "destino que no está")

	req, _, err := e.svc.RequestTransfer(ctx, owner, e.proj, "@ajena", "web")
	if err != nil {
		t.Fatal(err)
	}
	if e.reads(recibe, e.proj) {
		t.Fatal("pedirlo dio acceso")
	}
	if n := e.porContestar(t, recibe); n != 1 {
		t.Fatalf("peticiones por contestar: %d", n)
	}
	_, _, err = e.svc.RequestTransfer(ctx, owner, e.proj, "ajena", "web")
	wantKind(t, err, accounts.KindConflict, "una sola pendiente por proyecto")

	seen := e.visto(t, recibe, dest, req)
	_, _, err = e.svc.AcceptTransfer(ctx, e.caller(e.outsider), dest, req.ID, seen)
	wantKind(t, err, accounts.KindNotFound, "quien no es dueño del destino no la contesta")

	p, _, err := e.svc.AcceptTransfer(ctx, e.caller(recibe), dest, req.ID, seen)
	if err != nil {
		t.Fatal(err)
	}
	if p.OrgID != dest.ID || !e.reads(recibe, p) || e.reads(e.reader, p) {
		t.Fatalf("quedó mal: %+v", p)
	}
	_, _, err = e.svc.AcceptTransfer(ctx, e.caller(recibe), dest, req.ID, seen)
	wantKind(t, err, accounts.KindNotFound, "no se acepta dos veces")
}

func TestAceptarElTraspasoVuelveAComprobarlo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	dest, recibe := e.ajena(t, "ajena")
	req, _, err := e.svc.RequestTransfer(ctx, e.caller(e.owner), e.proj, "ajena", "web")
	if err != nil {
		t.Fatal(err)
	}
	seen := e.visto(t, recibe, dest, req)

	_, _, err = e.svc.AcceptTransfer(ctx, e.caller(recibe), dest, req.ID, accounts.SeenTransfer{Visibility: authz.VisPublic, Kept: seen.Kept})
	wantKind(t, err, accounts.KindConflict, "vio otra visibilidad")
	_, _, err = e.svc.AcceptTransfer(ctx, e.caller(recibe), dest, req.ID, accounts.SeenTransfer{Visibility: seen.Visibility, Kept: seen.Kept + 1})
	wantKind(t, err, accounts.KindConflict, "vio otros accesos")

	if err := e.svc.SetMemberRole(ctx, e.caller(e.admin), e.org, e.owner.ID, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	_, _, err = e.svc.AcceptTransfer(ctx, e.caller(recibe), dest, req.ID, seen)
	wantKind(t, err, accounts.KindConflict, "quien lo pidió ya no es dueño del origen")

	p, err := e.q.GetProjectByID(ctx, e.proj.ID)
	if err != nil || p.OrgID != e.org.ID {
		t.Fatalf("se movió: %v %v", p.OrgID, err)
	}

	if _, err := e.pool.Exec(ctx, "UPDATE project_transfer_requests SET expires_at = now() - interval '1 minute' WHERE id = $1", req.ID); err != nil {
		t.Fatal(err)
	}
	_, _, err = e.svc.AcceptTransfer(ctx, e.caller(recibe), dest, req.ID, seen)
	wantKind(t, err, accounts.KindNotFound, "vencida")
}

func TestTraspasoRechazadoAnuladoYBloqueado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	dest, recibe := e.ajena(t, "ajena")
	_, otro := e.ajena(t, "tercera")
	owner := e.caller(e.owner)

	req, _, err := e.svc.RequestTransfer(ctx, owner, e.proj, "ajena", "web")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RejectTransfer(ctx, e.caller(recibe), dest, req.ID); err != nil {
		t.Fatal(err)
	}
	_, _, err = e.svc.RequestTransfer(ctx, owner, e.proj, "ajena", "web")
	wantKind(t, err, accounts.KindConflict, "tras un rechazo hay pausa")

	req, third, err := e.svc.RequestTransfer(ctx, owner, e.proj, "tercera", "web")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CancelTransferRequest(ctx, owner, e.proj, req.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ReadIncomingTransfer(ctx, e.caller(otro), third, req.ID)
	wantKind(t, err, accounts.KindNotFound, "anulada")

	if err := e.q.BlockUser(ctx, store.BlockUserParams{BlockerID: otro.ID, BlockedID: e.owner.ID}); err != nil {
		t.Fatal(err)
	}
	req, _, err = e.svc.RequestTransfer(ctx, owner, e.proj, "tercera", "web")
	if err != nil {
		t.Fatal("el bloqueo no se le dice a quien pide:", err)
	}
	if n := e.porContestar(t, otro); n != 0 {
		t.Errorf("la petición de una cuenta bloqueada le llega: %d", n)
	}
	_, err = e.svc.ReadIncomingTransfer(ctx, e.caller(otro), third, req.ID)
	wantKind(t, err, accounts.KindNotFound, "bloqueada")
}

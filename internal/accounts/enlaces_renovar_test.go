package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Cambiar un enlace por uno nuevo pide lo mismo que crearlo, no sale de su ámbito y no da más que el anterior.
func TestRenovarEnlaceNoAmplíaNada(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	old, inv, err := e.svc.CreateLink(ctx, e.caller(e.owner), e.org, &e.proj, accounts.LinkSpec{Role: authz.RoleContributor, Note: "para Ana", Uses: 3})
	if err != nil {
		t.Fatal(err)
	}
	sigue := func(what string) {
		t.Helper()
		if _, err := e.svc.LookupInvitation(ctx, old, uuid.Nil); err != nil {
			t.Fatalf("%s: el enlace anterior dejó de valer: %v", what, err)
		}
	}
	renew := func(c accounts.Caller, p *store.Project, id uuid.UUID) (string, store.OrgInvitation, error) {
		return e.svc.RenewLink(ctx, c, e.org, p, id)
	}
	token, _, err := renew(e.caller(e.reader), &e.proj, inv.ID)
	wantKind(t, err, accounts.KindForbidden, "un lector no lo renueva")
	if token != "" {
		t.Fatal("un lector no recibe el secreto")
	}
	sigue("lector")
	token, _, err = renew(e.caller(e.nueva(t, "ajena")), &e.proj, inv.ID)
	if err == nil || token != "" {
		t.Fatal("alguien de fuera no lo renueva")
	}
	sigue("de fuera")
	token, _, err = renew(e.caller(e.owner), nil, inv.ID)
	wantKind(t, err, accounts.KindNotFound, "el de un proyecto no se renueva como de la organización")
	if token != "" {
		t.Fatal("fuera de su ámbito no hay secreto")
	}
	sigue("otro ámbito")

	// Con dos usos gastados de tres, el nuevo trae uno; el plazo, el rol y la nota son los mismos.
	e.exec(t, "UPDATE org_invitations SET uses = 2 WHERE id = $1", inv.ID)
	token, neu, err := renew(e.caller(e.owner), &e.proj, inv.ID)
	if err != nil {
		t.Fatal(err)
	}
	plazo := neu.ExpiresAt.Time.Sub(neu.CreatedAt.Time) - inv.ExpiresAt.Time.Sub(inv.CreatedAt.Time)
	if token == old || neu.MaxUses != 1 || neu.Role != inv.Role || neu.Note != "para Ana" || neu.CreaCuentas || plazo.Abs().Hours() >= 1 {
		t.Fatalf("el nuevo: %+v (diferencia de plazo %v)", neu, plazo)
	}
	enlaceGone(t, e, old, uuid.Nil, "el anterior")
	_, _, err = renew(e.caller(e.owner), &e.proj, inv.ID)
	wantKind(t, err, accounts.KindNotFound, "el anulado no se renueva")

	// Caducado sí se renueva; con el cupo del día gastado, no, y el que había se queda sin anular.
	e.exec(t, "UPDATE org_invitations SET expires_at = now() - interval '1 day', created_at = now() - interval '8 days' WHERE id = $1", neu.ID)
	e.exec(t, "INSERT INTO member_invites_sent (user_id, sent_at) SELECT $1, now() FROM generate_series(1, $2::int)", e.owner.ID, accounts.MaxInvitesPerDay)
	token, _, err = renew(e.caller(e.owner), &e.proj, neu.ID)
	wantKind(t, err, accounts.KindRate, "renovar gasta del mismo cupo que crear")
	if token != "" {
		t.Fatal("sin cupo no hay secreto")
	}
	var revoked bool
	if err := e.pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM org_invitations WHERE id = $1", neu.ID).Scan(&revoked); err != nil || revoked {
		t.Fatalf("sin cupo, el caducado se queda como estaba: %v %v", revoked, err)
	}
	e.exec(t, "DELETE FROM member_invites_sent")
	if _, again, err := renew(e.caller(e.owner), &e.proj, neu.ID); err != nil || !again.ExpiresAt.Time.After(again.CreatedAt.Time) {
		t.Fatalf("el caducado se renueva: %+v %v", again, err)
	}
}

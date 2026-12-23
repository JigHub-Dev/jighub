package rls_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Lo guardado de quien se quitó (org_former_members) es de su organización: con la política puesta, desde otra no se lee, no
// se cambia, no se borra ni se escribe.
func TestAntiguosMiembrosNoCruzanDeOrganizacion(t *testing.T) {
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	bg := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	q, aq := store.New(admin), store.New(db.Joined{Pool: app})
	user, err := q.CreateUser(bg, store.CreateUserParams{Handle: "duena", DisplayName: "duena"})
	check(err)
	check(q.SetInstanceAdmin(bg, store.SetInstanceAdminParams{ID: user.ID, IsInstanceAdmin: true}))
	user, err = q.GetUser(bg, user.ID)
	check(err)
	gone, err := q.CreateUser(bg, store.CreateUserParams{Handle: "quitada", DisplayName: "quitada"})
	check(err)
	setup := accounts.New(admin, authz.New(q))
	caller := accounts.Caller{Actor: authz.ActorOf(user), IP: "203.0.113.7"}
	a, err := setup.CreateOrg(bg, caller, "norte", "norte", false)
	check(err)
	b, err := setup.CreateOrg(bg, caller, "sur", "sur", false)
	check(err)
	norte, sur := rls.WithOrg(bg, a.ID), rls.WithOrg(bg, b.ID)

	save := store.SaveFormerMemberParams{OrgID: a.ID, UserID: gone.ID, Role: "contributor", Teams: []byte("[]"), Projects: []byte("[]")}
	check(aq.SaveFormerMember(norte, save))
	since := pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}
	list := func(ctx context.Context) int {
		t.Helper()
		rows, err := aq.ListFormerMembers(ctx, store.ListFormerMembersParams{OrgID: a.ID, Since: since})
		check(err)
		return len(rows)
	}
	if n := list(norte); n != 1 {
		t.Fatalf("la suya se ve: %d", n)
	}
	if n := list(sur); n != 0 {
		t.Fatalf("desde otra organización se leen %d", n)
	}
	if _, err := aq.GetFormerMember(sur, store.GetFormerMemberParams{OrgID: a.ID, UserID: gone.ID, Since: since}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("leer una fila de otra organización: %v", err)
	}
	tag, err := app.Exec(sur, "UPDATE org_former_members SET role = 'owner'")
	check(err)
	if tag.RowsAffected() != 0 {
		t.Fatal("desde otra organización se cambió lo guardado")
	}
	check(aq.DeleteFormerMember(sur, store.DeleteFormerMemberParams{OrgID: a.ID, UserID: gone.ID}))
	if n := list(norte); n != 1 {
		t.Fatal("desde otra organización se borró lo guardado")
	}
	save.Role = "owner"
	if err := aq.SaveFormerMember(sur, save); err == nil {
		t.Fatal("desde otra organización se escribió en esta")
	}
}

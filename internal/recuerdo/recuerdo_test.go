package recuerdo_test

import (
	"context"
	"testing"

	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/recuerdo"
	"jighub/internal/store"
)

// Quitar el acceso se nota en la petición siguiente, y dentro de la misma si es ella la que lo quita.
func TestUnCambioDeLaPeticionSeVeEnSeguida(t *testing.T) {
	pool := dbtest.Pool(t)
	q := recuerdo.Queries{Queries: store.New(db.Joined{Pool: pool})}
	ctx := db.Remember(context.Background())
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	role := func(ctx context.Context) string {
		r, _ := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID})
		return r
	}
	if got := role(ctx); got != "owner" {
		t.Fatalf("rol: %q", got)
	}
	// Otra petición se lo cambia: esta sigue con lo que leyó (dura lo que ella), la siguiente ya no.
	if _, err := pool.Exec(context.Background(), "UPDATE org_members SET role = 'reader' WHERE user_id = $1", u.ID); err != nil {
		t.Fatal(err)
	}
	if got := role(ctx); got != "owner" {
		t.Fatalf("no se recordó dentro de la petición: %q", got)
	}
	if got := role(db.Remember(context.Background())); got != "reader" {
		t.Fatalf("la petición siguiente tiene que verlo: %q", got)
	}
	// Ella misma cambia algo: se olvida.
	if _, err := pool.Exec(ctx, "DELETE FROM org_members WHERE user_id = $1", u.ID); err != nil {
		t.Fatal(err)
	}
	if got := role(ctx); got != "" {
		t.Fatalf("tras quitarlo en la misma petición: %q", got)
	}
}

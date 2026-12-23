package searchwatch

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/diferido"
	"jighub/internal/store"
)

// Una búsqueda guardada con un token guarda su alcance; revocado, queda apagada hasta que la persona la guarda otra vez.
func TestLaBusquedaGuardadaNoSobreviveASuToken(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	must(err)
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "a", Name: "a", JigdProject: "a", Visibility: "private"})
	must(err)
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	must(err)
	must(q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}))
	row, err := q.CreateToken(ctx, store.CreateTokenParams{UserID: ana.ID, Name: "t", Prefix: "t", TokenHash: []byte("t"),
		Permissions: []string{string(authz.ProjectRead), string(authz.UserCommunity)}, ProjectIds: []uuid.UUID{p.ID}, CreatedBy: &ana.ID,
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
	must(err)
	scope := diferido.ScopeOf(row)
	svc := New(pool, q, nil)
	in := Search{Query: "proyecto:equipo/a antigua"}
	saved, err := svc.For(&scope).Add(ctx, ana.ID, in)
	must(err)
	state := func() (kind string, off bool) {
		t.Helper()
		must(pool.QueryRow(ctx, `SELECT token_kind, off_at IS NOT NULL FROM code_searches WHERE id = $1`, saved.ID).Scan(&kind, &off))
		return
	}
	if kind, off := state(); kind != diferido.Personal || off {
		t.Fatalf("guardada con token: %q %v", kind, off)
	}

	_, err = pool.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, row.ID)
	must(err)
	must(svc.Sweep(ctx))
	if _, off := state(); !off {
		t.Fatal("revocado el token, se sigue mirando")
	}
	list, err := svc.List(ctx, ana.ID)
	must(err)
	if len(list) != 1 || !list[0].Off {
		t.Fatalf("la lista no dice que está apagada: %+v", list)
	}

	_, err = svc.Add(ctx, ana.ID, in)
	must(err)
	if kind, off := state(); kind != "" || off {
		t.Fatalf("guardada otra vez por la persona: %q %v", kind, off)
	}
}

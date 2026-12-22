package auth_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

func TestCloseAccess(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	a, err := auth.New(pool, q, base, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	account := func(handle string) uuid.UUID {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.NewSession(ctx, u.ID, auth.Client{}); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at)
			VALUES ($1, 't', 'p', sha256($2), '{project.read}', now() + interval '1 day')`, u.ID, []byte(handle)); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	quedan := func(user uuid.UUID) (s, k int) {
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sessions WHERE user_id = $1),
			(SELECT count(*) FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL)`, user).Scan(&s, &k); err != nil {
			t.Fatal(err)
		}
		return s, k
	}
	ana, beto := account("ana"), account("beto")
	if c, err := a.CloseAccess(ctx, ana, false); err != nil || c != (auth.Closed{Sessions: 1}) {
		t.Fatalf("solo sesiones: %+v %v", c, err)
	}
	if s, k := quedan(ana); s != 0 || k != 1 {
		t.Errorf("ana sin --con-tokens: %d sesiones, %d tokens", s, k)
	}
	if s, k := quedan(beto); s != 1 || k != 1 {
		t.Errorf("la otra cuenta se tocó: %d sesiones, %d tokens", s, k)
	}
	if c, err := a.CloseAccess(ctx, uuid.Nil, true); err != nil || c.Sessions != 1 || c.Tokens != 2 {
		t.Fatalf("todas, con tokens: %+v %v", c, err)
	}
	if s, k := quedan(beto); s != 0 || k != 0 {
		t.Errorf("beto tras --todas: %d sesiones, %d tokens", s, k)
	}
}

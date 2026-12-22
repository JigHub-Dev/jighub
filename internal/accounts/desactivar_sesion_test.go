package accounts_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/secret"
	"jighub/internal/store"
)

// Desactivar mientras esa cuenta está abriendo una sesión: la sesión que se confirma a mitad también cae.
func TestDesactivarEsperaLaSesionQueSeAbre(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	opening, err := e.pool.Begin(ctx)
	must(err)
	defer func() { _ = opening.Rollback(context.Background()) }()
	_, err = store.New(opening).LockActiveUser(ctx, e.outsider.ID)
	must(err)
	var opener int32
	must(opening.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&opener))
	_, err = opening.Exec(ctx, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 day')",
		secret.Hash("a-medias"), e.outsider.ID)
	must(err)

	done := make(chan error, 1)
	go func() {
		_, err := e.svc.AdminSetDisabled(ctx, e.caller(e.admin), e.outsider.Handle, true)
		done <- err
	}()
	for blocked := false; !blocked; {
		select {
		case err := <-done:
			t.Fatalf("desactivar no esperó a la sesión: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
		must(e.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid)))", opener).Scan(&blocked))
	}
	must(opening.Commit(ctx))
	must(<-done)
	var n int
	must(e.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE user_id = $1", e.outsider.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("quedan %d sesiones de una cuenta desactivada", n)
	}
}

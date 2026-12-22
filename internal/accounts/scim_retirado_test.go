package accounts

import (
	"context"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// SCIM elige otro nombre cuando el que pide el directorio fue de una cuenta borrada.
func TestScimNoReusaElNombreDeUnaCuentaBorrada(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "julia", DisplayName: "Julia"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET handle = 'cuenta-borrada-0000000001', deleted_at = now() WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	h, err := uniqueScimHandle(ctx, q, "julia@equipo.test")
	if err != nil || h != "julia-2" {
		t.Fatalf("nombre %q, %v", h, err)
	}
}

package review

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Lo que se trae de una vez contesta lo mismo que cada consulta suelta, y sin volver a la base: de ello sale a quién no se
// le puede pedir una revisión.
func TestLasCuentasDeUnaVezSonLasDeUnaEnUna(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	person := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	person("ana")
	bea := person("bea")
	ido := person("ido")
	for _, sql := range []string{
		`INSERT INTO renamed_names (kind, slug, subject) VALUES ('user', 'beatriz', '` + bea.ID.String() + `')`,
		`UPDATE users SET handle = 'cuenta-borrada-0000000001', deleted_at = now() WHERE id = '` + ido.ID.String() + `'`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	written := []string{"ana", "Ana/sub", "beatriz", "Beatriz/x", "ido", "Ido/y", "nadie", "carril/sub", ""}
	m := newMemoQ(q)
	if err := m.recordarCuentas(ctx, written); err != nil {
		t.Fatal(err)
	}
	m.Querier = nil // lo que no se haya traído revienta aquí

	// answer es lo que approvals saca de las tres consultas para un nombre.
	answer := func(from store.Querier, name string) (found []uuid.UUID) {
		u, err := from.GetUserByHandleLower(ctx, name)
		if errors.Is(err, pgx.ErrNoRows) {
			u, err = from.GetUserByFormerHandle(ctx, strings.ToLower(name))
		}
		if errors.Is(err, pgx.ErrNoRows) {
			gone, err := from.ListDeletedUsersByHandle(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			for _, g := range gone {
				found = append(found, g.ID)
			}
			return found
		}
		if err != nil {
			t.Fatal(err)
		}
		return []uuid.UUID{u.ID}
	}
	some := 0
	for _, w := range written {
		root, _, _ := strings.Cut(w, "/")
		for _, n := range []string{w, root} {
			if n == "" {
				continue
			}
			want, got := answer(q, n), answer(m, n)
			some += len(want)
			if !slices.Equal(want, got) {
				t.Errorf("%q: de una vez %v, suelta %v", n, got, want)
			}
		}
	}
	if some < 5 {
		t.Fatalf("la prueba no encuentra las cuentas que sembró: %d", some)
	}
}

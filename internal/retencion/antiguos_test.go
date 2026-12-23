package retencion_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/retencion"
	"jighub/internal/store"
)

func TestLosAntiguosMiembrosVencidosSeBorran(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ctx := context.Background()
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for handle, days := range map[string]int{"vencida": retencion.DiasAntiguosMiembros + 1, "reciente": retencion.DiasAntiguosMiembros - 1} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO org_former_members (org_id, user_id, role, removed_at) VALUES ($1, $2, 'reader', $3)`,
			org.ID, u.ID, now.AddDate(0, 0, -days)); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := retencion.PurgarAntiguosMiembros(ctx, pool, now); err != nil || n != 1 {
		t.Fatalf("borradas %d: %v", n, err)
	}
	var left string
	if err := pool.QueryRow(ctx, `SELECT u.handle FROM org_former_members f JOIN users u ON u.id = f.user_id`).Scan(&left); err != nil || left != "reciente" {
		t.Fatalf("queda %q: %v", left, err)
	}
}

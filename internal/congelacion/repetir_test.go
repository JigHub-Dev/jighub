package congelacion_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Al acabar una ventana semanal se pone la siguiente, una semana (o las que hagan falta) después, y solo una.
func TestLaVentanaSemanalSeRepite(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "hielo", Name: "Hielo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-hielo", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 30, 12, 0, 0, 0, time.UTC)
	starts := time.Date(2030, 1, 4, 18, 0, 0, 0, time.UTC) // tres semanas antes
	if _, err := pool.Exec(ctx, `INSERT INTO freeze_windows (project_id, starts_at, ends_at, reason, repeat_weekly) VALUES ($1, $2, $3, 'fin de semana', true)`,
		p.ID, starts, starts.Add(62*time.Hour)); err != nil {
		t.Fatal(err)
	}
	s := congelacion.New(pool, authz.New(q))
	s.Now = func() time.Time { return now }
	for range 2 {
		if err := s.Repeat(ctx); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.List(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2030, 2, 1, 18, 0, 0, 0, time.UTC)
	if len(list) != 1 || !list[0].Weekly || !list[0].Starts.Equal(want) || !list[0].Ends.Equal(want.Add(62*time.Hour)) {
		t.Fatalf("ventanas: %+v", list)
	}
}

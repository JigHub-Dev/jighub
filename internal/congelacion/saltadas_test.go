package congelacion_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Un cambio que entra con la ventana en vigor queda en la auditoría y avisa a quien mantiene, una sola vez; antes de la ventana
// o con un tronco que no es principal, no.
func TestLoQueEntraDuranteUnaCongelacionSeAvisa(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "escarcha", Name: "Escarcha"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "duena-escarcha", DisplayName: "Dueña"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-escarcha", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	s := congelacion.New(pool, authz.New(q))
	who := accounts.Caller{Actor: authz.ActorOf(u)}
	if _, err := s.Create(ctx, who, p, congelacion.Input{Ends: time.Now().Add(time.Hour), Reason: "entrega"}); err != nil {
		t.Fatal(err)
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, p.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const notices = `SELECT count(*) FROM notifications WHERE project_id = $1 AND kind = 'regla-saltada'`
	s.Landed(ctx, p, 4, "claude", time.Now().Add(-time.Hour))
	if n := count(notices); n != 0 {
		t.Fatalf("antes de la ventana: %d avisos", n)
	}
	in := time.Now().Add(time.Minute)
	if w, found, err := s.SkippedAt(ctx, p.ID, in); err != nil || !found || w.Reason != "entrega" || len(w.Passes) != 0 {
		t.Fatalf("ventana saltada: %v %v %+v", err, found, w)
	}
	for range 2 {
		s.Landed(ctx, p, 5, "claude", in)
	}
	if n := count(notices); n != 1 {
		t.Fatalf("avisos: %d", n)
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE resource_id = $1::text AND action = 'project.freeze.skipped'`); n == 0 {
		t.Fatal("no quedó en la auditoría")
	}
}

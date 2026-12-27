package live_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Un reparo cuyo autor no se puede leer no se publica a medias: publicado sin él no se repite y quien responde no se entera.
func TestUnReparoSinPoderLeerDeQuienEsSeReintenta(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	u, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	f.set(map[string]any{"id": 2, "opened_ms": time.Now().UnixMilli(), "suspects": []int{2}}, "")
	w := &live.Watcher{Q: q, JD: serve(t, f), Hub: notify.New(q, nil, live.NewBus()), Bus: live.NewBus(), OrgSlug: "equipo"}
	if _, err := pool.Exec(ctx, "ALTER TABLE trunk_index RENAME TO trunk_index_fuera"); err != nil {
		t.Fatal(err)
	}
	if err := w.Step(ctx, p); err == nil {
		t.Error("sin poder leer de quién es, la pasada no se da por buena")
	}
	if got := countKind(t, q, u, "reparo"); len(got) != 0 {
		t.Fatalf("se publicó sin autor: %+v", got)
	}
	if _, err := pool.Exec(ctx, "ALTER TABLE trunk_index_fuera RENAME TO trunk_index"); err != nil {
		t.Fatal(err)
	}
	f.set(nil, "")
	if err := w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := countKind(t, q, u, "reparo"); len(got) != 1 {
		t.Fatalf("al volver a leerse sale una vez: %+v", got)
	}
}

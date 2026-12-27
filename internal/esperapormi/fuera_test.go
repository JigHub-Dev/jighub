package esperapormi

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
)

// Las propuestas de fuera de varios proyectos se leen juntas: salen las mismas que proyecto a proyecto y con muchas menos idas a
// la base.
func TestOutsideReadsProjectsTogether(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 8)
	pool, asked := dbtest.Contado(t, w.pool)
	q := store.New(db.Joined{Pool: pool}) // como en el servidor
	s := w.svc
	s.Q, s.Authz, s.Community = q, authz.New(q), community.New(pool, q)
	s, err := s.batched(ctx, w.actor, w.visible)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[uuid.UUID]store.Project{}
	for _, p := range w.visible {
		byID[p.ID] = p
		if !s.Authz.Can(ctx, w.actor, authz.ProjectSettings, authz.ProjectRes(p)) {
			t.Fatalf("no mantiene %s", p.Slug)
		}
	}

	asked.Tomar("")
	var want []porrevisar.Item
	for _, p := range w.visible {
		list, err := s.Community.OutsideProposals(ctx, w.actor, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range list {
			want = append(want, porrevisar.Item{Kind: KindOutside, Project: p.ID, Number: int(a.Number)})
		}
	}
	apartIdas, apart := asked.Idas(), len(asked.Tomar(""))

	got, truncated, err := s.outside(ctx, w.actor, byID)
	if err != nil {
		t.Fatal(err)
	}
	idas, queries := asked.Idas(), len(asked.Tomar(""))
	t.Logf("proyecto a proyecto: %d consultas en %d idas; juntas: %d consultas en %d idas", apart, apartIdas, queries, idas)

	type proposal struct {
		project uuid.UUID
		number  int
	}
	left := map[proposal]bool{}
	for _, it := range want {
		left[proposal{it.Project, it.Number}] = true
	}
	if truncated || len(want) != 32 || len(got) != len(want) {
		t.Fatalf("salen %d de %d (truncada %v)", len(got), len(want), truncated)
	}
	for _, it := range got {
		if k := (proposal{it.Project, it.Number}); it.Kind != KindOutside || !left[k] {
			t.Errorf("de más o repetida: %+v", it)
		} else {
			delete(left, k)
		}
	}
	if idas*3 > apartIdas {
		t.Errorf("no van juntas: %d idas, proyecto a proyecto %d", idas, apartIdas)
	}
}

package community_test

import (
	"testing"

	"jighub/internal/community"
	"jighub/internal/store"
)

// Con muchos proyectos, «En movimiento» ordena por la puntuación guardada y la paginación sigue ese orden.
func TestExploreOrdenaPorLaPuntuacionGuardada(t *testing.T) {
	defer community.SetExploreExactForTest(0)()
	e := newEnv(t)
	for slug, score := range map[string]float64{"ana": 0.1, "bea": 0.9, "caro": 0.5} {
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: p.ID, Topics: []string{"orden"}, Listed: true, DiscussionsOn: true}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.UpsertProjectGallery(e.ctx, store.UpsertProjectGalleryParams{ProjectID: p.ID, Score: score}); err != nil {
			t.Fatal(err)
		}
	}
	q := community.ExploreQuery{Sort: community.SortMoving, Topic: "orden", Limit: 2}
	for offset, want := range map[int][]string{0: {"bea", "caro"}, 2: {"ana"}} {
		q.Offset = offset
		cards, total, err := e.svc.Explore(e.ctx, q)
		if err != nil || total != 3 || len(cards) != len(want) {
			t.Fatalf("desde %d: total=%d tarjetas=%d err=%v", offset, total, len(cards), err)
		}
		for i, c := range cards {
			if c.Project.Slug != want[i] {
				t.Fatalf("desde %d: %s en el puesto %d, quiero %s", offset, c.Project.Slug, i, want[i])
			}
		}
	}
}

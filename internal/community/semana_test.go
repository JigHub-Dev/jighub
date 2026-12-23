package community_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

func (e *env) publico(t *testing.T, slug string) store.Project {
	t.Helper()
	p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: p.ID, Topics: []string{"semana"}, Listed: true, DiscussionsOn: true}); err != nil {
		t.Fatal(err)
	}
	return p
}

// «Esta semana» premia lo verificado y la gente distinta: cuarenta cambios de una persona y sus agentes pesan menos que dos de
// dos personas, y lo que no está en verde o ya se revirtió no cuenta.
func TestEstaSemanaOrdenaPorGenteNoPorVolumen(t *testing.T) {
	e := newEnv(t)
	volumen, dos, sinVerde, viejo := e.publico(t, "volumen"), e.publico(t, "dos"), e.publico(t, "sinverde"), e.publico(t, "viejo")
	for i := int64(1); i <= 40; i++ {
		e.land(t, volumen, i, "robot-ana", "ana", "t", time.Hour)
	}
	e.run(t, volumen, time.Minute, true, 40)
	e.land(t, dos, 1, "ana", "ana", "t", time.Hour)
	e.land(t, dos, 2, "beto", "beto", "t", time.Hour)
	e.run(t, dos, time.Minute, true, 2)
	e.land(t, sinVerde, 1, "beto", "beto", "t", time.Hour)
	e.run(t, sinVerde, time.Minute, false, 1)
	e.land(t, viejo, 1, "ana", "ana", "t", 9*24*time.Hour)
	e.run(t, viejo, time.Minute, true, 1)

	cards, total, err := e.svc.Explore(e.ctx, community.ExploreQuery{Sort: community.SortWeek, Topic: "semana", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(cards) != 2 || cards[0].Project.Slug != "dos" || cards[1].Project.Slug != "volumen" {
		t.Fatalf("total=%d tarjetas=%+v", total, cards)
	}
	week, err := e.svc.WeekOf(e.ctx, []uuid.UUID{volumen.ID, dos.ID, sinVerde.ID, viejo.ID})
	if err != nil {
		t.Fatal(err)
	}
	if week[volumen.ID].People != 1 || week[dos.ID].People != 2 {
		t.Fatalf("personas: %+v", week)
	}
	if _, ok := week[sinVerde.ID]; ok {
		t.Error("lo que no está en verde no cuenta")
	}
	// Revertido lo de beto, en «dos» queda una sola persona y deja de estar limpia.
	e.revert(t, dos, 3, 2)
	week, err = e.svc.WeekOf(e.ctx, []uuid.UUID{dos.ID})
	if err != nil {
		t.Fatal(err)
	}
	if w := week[dos.ID]; w.People != 1 || w.Clean {
		t.Fatalf("tras revertir: %+v", w)
	}
	gal, n, err := e.svc.Gallery(e.ctx, community.GalleryQuery{Sort: community.SortWeek, Topic: "semana", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(gal) != 1 || gal[0].Week == nil || gal[0].Slug != "volumen" {
		t.Fatalf("galería: %d %+v", n, gal)
	}
}

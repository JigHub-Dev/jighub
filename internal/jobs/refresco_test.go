package jobs

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// El refresco va a su cola, no se repite mientras otro igual espera o corre, y solo se pide lo atrasado o la tanda del minuto.
func TestRefrescoSoloDeLoQueToca(t *testing.T) {
	o := RefreshTrunkArgs{}.InsertOpts()
	if o.Queue != QueueRefresh || o.MaxAttempts != periodicAttempts || !o.UniqueOpts.ByArgs || o.UniqueOpts.ByPeriod != 0 {
		t.Fatalf("opciones = %+v", o)
	}
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	toca := func(slot int32) bool {
		t.Helper()
		ids, err := q.ListProjectsToRefresh(ctx, store.ListProjectsToRefreshParams{Slots: refreshSlots, Slot: slot})
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(ids, p.ID)
	}
	veces := func() (n int) {
		for slot := range int32(refreshSlots) {
			if toca(slot) {
				n++
			}
		}
		return n
	}
	if veces() != refreshSlots {
		t.Fatal("sin índice, le toca cada minuto")
	}
	alDia := func(id uuid.UUID) {
		t.Helper()
		if err := q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: id, IndexedTip: 0}); err != nil {
			t.Fatal(err)
		}
		if err := q.UpsertProjectGallery(ctx, store.UpsertProjectGalleryParams{ProjectID: id}); err != nil {
			t.Fatal(err)
		}
	}
	alDia(p.ID)
	if n := veces(); n != 1 {
		t.Fatalf("al día, solo en su tanda: %d", n)
	}
	if err := q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: 3}); err != nil {
		t.Fatal(err)
	}
	if veces() != refreshSlots {
		t.Fatal("con las rutas atrasadas, le toca cada minuto")
	}
}

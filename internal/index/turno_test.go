package index_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/index"
	"jighub/internal/store"
)

// Varias puestas al día a la vez del mismo proyecto no repiten el trabajo: cada @N lo trae una sola.
func TestRefreshALaVezNoRepite(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	jd := fakeLog(t, 450)
	var added atomic.Int64
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, _, err := index.Refresh(ctx, q, jd, p)
			if err != nil {
				t.Error(err)
			}
			added.Add(int64(n))
		}()
	}
	wg.Wait()
	if added.Load() != 450 {
		t.Fatalf("añadidos entre todas: %d, se esperaban 450", added.Load())
	}
}

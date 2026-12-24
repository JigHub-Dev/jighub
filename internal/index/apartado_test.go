package index_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/index"
	"jighub/internal/store"
)

func TestRefreshGoesOnPastARecordItCannotStore(t *testing.T) {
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
	jd := fakeLogWith(t, 5, 0, func(tx int, rec map[string]any) {
		switch tx {
		case 2:
			rec["motive"], rec["task"], rec["agent"] = "a\x00b", "t\x00", "ana\x00"
		case 3:
			rec["kind"] = map[string]any{"type": "otro"} // la tabla no admite otra clase
		}
	})
	added, tip, err := index.Refresh(ctx, q, jd, p)
	if err != nil || added != 4 || tip != 5 {
		t.Fatalf("añadidos=%d punta=%d err=%v", added, tip, err)
	}
	state, err := q.GetIndexState(ctx, p.ID)
	if err != nil || state.IndexedTip != 5 {
		t.Fatalf("avance guardado: %+v %v", state, err)
	}
	var motive string
	if err := pool.QueryRow(ctx, `SELECT motive FROM trunk_index WHERE project_id = $1 AND tx = 2`, p.ID).Scan(&motive); err != nil || motive != "a\uFFFDb" {
		t.Fatalf("@2: %q %v", motive, err)
	}
	var keys []string
	if err := pool.QueryRow(ctx, `SELECT coalesce(array_agg(key), '{}') FROM instance_settings WHERE starts_with(key, $1)`, index.PrefijoApartado).Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || !strings.HasSuffix(keys[0], p.ID.String()+":3") {
		t.Fatalf("apartados: %v", keys)
	}
}

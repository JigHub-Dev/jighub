package releases_test

import (
	"context"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

func TestReservedTags(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), nil, t.TempDir())
	for _, tag := range []string{"nueva", "comparar"} {
		if _, err := svc.Create(ctx, p, conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}, trunks.Actor{Kind: "user", Name: "ana"}, 3, releases.Input{Tag: tag, Tx: 3}); !releases.IsUserError(err) {
			t.Fatalf("«%s» choca con una página de Versiones: %v", tag, err)
		}
	}
}

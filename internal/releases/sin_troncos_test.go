package releases_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Un montaje sin el servicio de troncos no se cae: publicar (o tocar el marcador) devuelve un error y no deja nada a medias.
func TestPublishWithoutTrunksIsAnError(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	who := trunks.Actor{Kind: "user", Name: "ana"}
	svc := releases.New(q, fakeJig{}, nil, nil, t.TempDir())

	if _, err := svc.Create(ctx, p, cp, who, 3, releases.Input{Tag: "v1", Tx: 3, Publish: true}); !errors.Is(err, releases.ErrNoTrunks) {
		t.Fatalf("publicar al crear: %v", err)
	}
	if _, err := svc.Get(ctx, p.ID, "v1"); !errors.Is(err, releases.ErrNotFound) {
		t.Fatalf("no debía quedar guardada: %v", err)
	}
	if _, err := svc.Create(ctx, p, cp, who, 3, releases.Input{Tag: "v2", Tx: 3}); err != nil {
		t.Fatalf("un borrador no pone marcador: %v", err)
	}
	if _, err := svc.Publish(ctx, p, cp, who, "v2"); !errors.Is(err, releases.ErrNoTrunks) {
		t.Fatalf("publicar un borrador: %v", err)
	}
	if err := svc.DeleteDraft(ctx, p, who, "v2"); !errors.Is(err, releases.ErrNoTrunks) {
		t.Fatalf("borrar un borrador: %v", err)
	}
}

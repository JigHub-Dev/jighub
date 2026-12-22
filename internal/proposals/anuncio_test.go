package proposals_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Un borrador sale como «propuesta abierta» al marcarlo lista, una sola vez; una que ya salió abierta no se repite.
func TestMarcarListaAnunciaLaPropuestaUnaSolaVez(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	fj := newFake(t)
	fj.seed("app", map[string]string{"README.md": "# app\n"})
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, fj, cs, trunks.New(q, noTrunks{}))
	svc.SetAccess(authz.New(q))
	cs.Register(svc.Kind())
	opened := 0
	cs.SetHook(func(_ context.Context, o conv.Occurrence) {
		if o.Kind == "proposal_opened" {
			opened++
		}
	})
	for _, draft := range []bool{true, false} {
		opened = 0
		in := readme(map[bool]string{true: "borrador", false: "abierta"}[draft])
		in.Draft = draft
		pr, err := svc.Create(ctx, p, ana, in)
		if err != nil {
			t.Fatal(err)
		}
		first := 1
		if draft {
			first = 0
		}
		if opened != first {
			t.Fatalf("borrador=%v al crear: %d avisos", draft, opened)
		}
		if !draft {
			if err := svc.MarkDraft(ctx, p, ana, pr.Number); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			if err := svc.MarkReady(ctx, p, ana, pr.Number); err != nil {
				t.Fatal(err)
			}
			if opened != 1 {
				t.Fatalf("borrador=%v al marcarla lista: %d avisos", draft, opened)
			}
			if err := svc.MarkDraft(ctx, p, ana, pr.Number); err != nil {
				t.Fatal(err)
			}
		}
	}
}

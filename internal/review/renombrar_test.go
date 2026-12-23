package review_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

// El nombre de antes de una persona no es un revisor más (un agente fantasma): nombrarlo es nombrarla a ella.
func TestRenombrarRevisorPedidoConElNombreDeAntes(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-revisores", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	bea, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bea.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Parent: 0, Kind: "land", Agent: "bea", Motive: "m", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: "beatriz", ID: bea.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: "bea", Subject: bea.ID, RenamedBy: &bea.ID}); err != nil {
		t.Fatal(err)
	}
	svc := review.New(q, conv.New(pool, q))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	all, err := svc.Candidates(ctx, cp)
	if err != nil || len(all) != 1 || all[0].Name != "beatriz" {
		t.Fatalf("candidatos: %+v %v", all, err)
	}
	for _, name := range []string{"bea", "@Bea", "beatriz"} {
		if who, err := svc.Reviewer(ctx, cp, name); err != nil || who.UserID == nil || *who.UserID != bea.ID {
			t.Errorf("Reviewer(%q) = %+v %v", name, who, err)
		}
	}
	if _, err := svc.Reviewer(ctx, cp, "nadie"); err != review.ErrNoReviewer {
		t.Errorf("quien no existe: %v", err)
	}
}

package review_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

// La pestaña trae las primeras, las últimas, los reparos abiertos más nuevos, el tramo pedido y la enlazada; la API, páginas.
func TestRevisionesPaginadas(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub-paginas", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	for i := range 80 {
		state := "ok"
		if i < 30 {
			state = "concern"
		}
		r, err := q.InsertReview(ctx, store.InsertReviewParams{ProjectID: p.ID, Tx: 3, State: state, ReviewerKind: "user",
			ReviewerName: "r" + strconv.Itoa(i%4), Body: "nota " + strconv.Itoa(i)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	svc := review.New(q, conv.New(pool, q))

	got, err := svc.LoadPage(ctx, proj, 3, review.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// 5 primeras, los 20 reparos abiertos más nuevos (puestos 11 a 30) y las 20 últimas.
	if len(got.Items) != 45 || len(got.Gaps) != 2 || got.Gaps[0] != (review.Gap{Before: 5, After: 5}) || got.Gaps[1] != (review.Gap{Before: 25, After: 30}) {
		t.Fatalf("primera: %d %+v", len(got.Items), got.Gaps)
	}
	if got, err = svc.LoadPage(ctx, proj, 3, review.PageRequest{After: 30, Review: &ids[55]}); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 66 || got.Items[45].ID != ids[55] {
		t.Fatalf("tramo y enlazada: %d %+v", len(got.Items), got.Gaps)
	}

	plan, err := svc.PlanList(ctx, proj, 3, nil, 50)
	if err != nil || len(plan.IDs) != 50 || plan.Next != ids[49].String() || plan.Bytes == 0 {
		t.Fatalf("plan: %d %q %v", len(plan.IDs), plan.Next, err)
	}
	if plan, err = svc.PlanList(ctx, proj, 3, &ids[49], 50); err != nil || len(plan.IDs) != 30 || plan.Next != "" || plan.IDs[0] != ids[50] {
		t.Fatalf("resto: %d %q %v", len(plan.IDs), plan.Next, err)
	}
	if _, err = svc.PlanList(ctx, proj, 4, &ids[49], 50); err != conv.ErrBadCursor {
		t.Fatalf("cursor de otro cambio: %v", err)
	}
	if names, err := svc.Reviewers(ctx, proj, 3); err != nil || len(names) != 4 {
		t.Fatalf("revisores: %v %v", names, err)
	}
	if copies, err := svc.Copies(ctx, proj, 3, []string{}, []uuid.UUID{ids[40]}); err != nil || len(copies) != 1 || copies[0].ID != ids[40] {
		t.Fatalf("copias: %v %v", copies, err)
	}
}

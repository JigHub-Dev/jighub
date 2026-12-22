package review_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

func TestSubmitBatch(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 3, Parent: 2, Kind: "land", Agent: "robot", Motive: "m", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	cs := conv.New(pool, q)
	svc := review.New(q, cs)
	actor := conv.User(ana.ID, "ana")
	sub := conv.Subject{Project: proj, Kind: "land", Key: "3"}
	pend := func(body string) {
		t.Helper()
		if _, err := cs.AddComment(ctx, sub, actor, conv.CommentInput{Body: body, Pending: true, Anchor: &conv.Anchor{Tx: 3, Path: "a.go", Side: "new", Line: 1}}); err != nil {
			t.Fatal(err)
		}
	}

	// «Comentar» sin pendientes no tiene nada que enviar; un tipo raro se rechaza.
	if _, err := svc.SubmitBatch(ctx, proj, "jighub", 3, actor, review.BatchComment, ""); !errors.Is(err, conv.ErrNoPending) {
		t.Fatalf("sin pendientes: %v", err)
	}
	if _, err := svc.SubmitBatch(ctx, proj, "jighub", 3, actor, "otro", ""); !errors.Is(err, review.ErrBatchState) {
		t.Fatalf("tipo raro: %v", err)
	}
	if _, err := svc.SubmitBatch(ctx, proj, "jighub", 99, actor, review.BatchOK, ""); !errors.Is(err, review.ErrNoLand) {
		t.Fatalf("land que no existe: %v", err)
	}

	// Con reparos sin texto: se rechaza y los comentarios siguen pendientes.
	pend("uno")
	pend("dos")
	if _, err := svc.SubmitBatch(ctx, proj, "jighub", 3, actor, review.BatchConcern, "  "); !errors.Is(err, review.ErrNeedBody) {
		t.Fatalf("reparo sin texto: %v", err)
	}
	if n, _ := cs.PendingCount(ctx, sub, ana.ID); n != 2 {
		t.Fatalf("no debió publicarse nada: %d pendientes", n)
	}

	// Con reparos y resumen: publica los dos comentarios y deja la revisión (un reparo abierto).
	n, err := svc.SubmitBatch(ctx, proj, "jighub", 3, actor, review.BatchConcern, "Falta cubrir el error")
	if err != nil || n != 2 {
		t.Fatalf("enviar con reparos: %d %v", n, err)
	}
	sums, _ := svc.Summaries(ctx, proj, []uint64{3})
	if sums[3].Open != 1 {
		t.Fatalf("resumen de revisión: %+v", sums[3])
	}
	got, _ := cs.Load(ctx, sub, conv.Viewer{})
	var kinds []string
	for _, e := range got.Entries {
		if e.Event != nil {
			kinds = append(kinds, e.Event.Kind)
		}
	}
	if got.Count != 2 || len(kinds) != 2 || kinds[0] != "review_submitted" || kinds[1] != "concern" {
		t.Fatalf("línea de tiempo: %v count=%d", kinds, got.Count)
	}

	// Revisado sin comentarios pendientes: solo la revisión.
	if n, err := svc.SubmitBatch(ctx, proj, "jighub", 3, actor, review.BatchOK, ""); err != nil || n != 0 {
		t.Fatalf("revisado sin pendientes: %d %v", n, err)
	}
	// Comentar con pendientes: sin revisión nueva.
	pend("tres")
	if n, err := svc.SubmitBatch(ctx, proj, "jighub", 3, actor, review.BatchComment, "Una duda más"); err != nil || n != 1 {
		t.Fatalf("comentar: %d %v", n, err)
	}
	if sums, _ := svc.Summaries(ctx, proj, []uint64{3}); sums[3].OK != 1 || sums[3].Open != 1 {
		t.Fatalf("resumen final: %+v", sums[3])
	}
}

package proposals_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// La versión guarda el nombre de cuando se subió: renombrarse después no la convierte en ajena en «por revisar».
func TestRenombrarseNoVuelveAjenaLaVersionPropia(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, ana, "maintainer")
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	if pr, err = svc.AddRevision(ctx, p, ana, pr.Number, readme("dos")); err != nil {
		t.Fatal(err)
	}
	// carmen opinó sobre la primera y la versión actual la subió ella.
	if _, err := pool.Exec(ctx, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, role, body, anchor_tx)
		VALUES ($1, 'proposal', $2::int::text, 'user', $3, 'carmen', 'comment', 'visto', 1)`, p.ID, pr.Number, carmen.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE proposal_revisions SET by_name = 'carmen' WHERE proposal_id = $1 AND rev = 2`, pr.ID); err != nil {
		t.Fatal(err)
	}
	check := func(when string, own bool) {
		t.Helper()
		seen, err := svc.LastReviewed(ctx, p, store.User{ID: carmen.ID}, pr.Number) // la API solo pasa el id
		if err != nil || seen[pr.Number].Own != own {
			t.Errorf("%s: la actual es suya: %+v (%v), se esperaba %v", when, seen[pr.Number], err, own)
		}
		rows, err := q.ListMyReviewedOpen(ctx, store.ListMyReviewedOpenParams{Me: carmen.ID, ProjectIds: []uuid.UUID{p.ID}, MaxRows: 10})
		if err != nil || (len(rows) == 0) != own {
			t.Errorf("%s: en su cola %d (%v)", when, len(rows), err)
		}
	}
	check("antes de renombrarse", true)
	if _, err := q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: "carmela", ID: carmen.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: "carmen", Subject: carmen.ID, RenamedBy: &carmen.ID}); err != nil {
		t.Fatal(err)
	}
	check("renombrada", true)
	// Si la actual la sube otra persona, vuelve a tocarle.
	if _, err := pool.Exec(ctx, `UPDATE proposal_revisions SET by_name = 'ana' WHERE proposal_id = $1 AND rev = 2`, pr.ID); err != nil {
		t.Fatal(err)
	}
	check("la subió otra persona", false)
}

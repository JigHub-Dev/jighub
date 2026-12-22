package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// El barrido anota cada eliminación con sus identificadores, la fecha y el motivo, nunca el texto.
func TestElBarridoAuditaLoQueElimina(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := rls.Maintenance(context.Background(), "prueba: el barrido")
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	svc := conv.New(pool, q)
	svc.PurgeEnabled = true
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_id, author_name, body, deleted_at, deleted_by, deleted_by_author)
		VALUES ($1, 'land', '1', 'comment', 'user', $2, 'ana', 'zzsecreto', now() - interval '31 days', 'ana', true) RETURNING id::text`, p.ID, ana.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := (&purgeTrashWorker{svc: svc, q: q}).Work(ctx, &river.Job[PurgeTrashArgs]{}); err != nil {
		t.Fatal(err)
	}
	var reason, deleted string
	var at time.Time
	if err := pool.QueryRow(ctx, `SELECT detail->>'motivo', detail->>'borrado', at FROM audit_events a
		WHERE action = 'conversation.purge' AND detail->>'comentario' = $1 AND a::text NOT LIKE '%zzsecreto%'`, id).Scan(&reason, &deleted, &at); err != nil {
		t.Fatal(err)
	}
	if reason == "" || deleted == "" || at.IsZero() {
		t.Fatalf("motivo %q, borrado %q, fecha %v", reason, deleted, at)
	}
}

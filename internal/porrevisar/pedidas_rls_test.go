package porrevisar_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// plan es un store.DBTX que, en vez de ejecutar, guarda el plan de la consulta.
type plan struct {
	store.DBTX
	lines []string
}

func (p *plan) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := p.DBTX.Query(ctx, "EXPLAIN "+sql, args...)
	if err != nil {
		return nil, err
	}
	p.lines, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return nil, pgx.ErrNoRows
}

func (p *plan) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return p.DBTX.Exec(ctx, sql, args...)
}

// «Lo que me pidieron revisar» usa un índice por cuenta y otro para las peticiones sin cuenta, y con seguridad por filas
// sigue saliendo solo lo de la organización de quien pregunta, aunque pida también proyectos de otra.
func TestRevisionesPedidasPorIndiceConRLS(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	var me, other uuid.UUID
	for handle, id := range map[string]*uuid.UUID{"yo-misma": &me, "otra-persona": &other} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (handle, display_name) VALUES ($1, $1) RETURNING id`, handle).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	var orgs, projects [2]uuid.UUID
	for i, slug := range []string{"una", "otra"} {
		if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name) VALUES ($1, $1) RETURNING id`, slug).Scan(&orgs[i]); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'p', 'p', $2) RETURNING id`,
			orgs[i], slug).Scan(&projects[i]); err != nil {
			t.Fatal(err)
		}
		// 1: a mi cuenta; 2: a mi nombre, sin cuenta; 3: a otra cuenta; 4: a mi nombre pero con la cuenta de otra; 5: cerrada.
		if _, err := pool.Exec(ctx, `INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_name, state)
			VALUES ($1, 1, 'yo-misma', 'user', $2, 'user', 'x', 'pending'), ($1, 2, 'Yo-Misma', 'user', NULL, 'user', 'x', 'pending'),
			       ($1, 3, 'otra-persona', 'user', $3, 'user', 'x', 'pending'), ($1, 4, 'yo-misma', 'user', $3, 'user', 'x', 'pending'),
			       ($1, 5, 'yo-misma', 'user', $2, 'user', 'x', 'done')`, projects[i], me, other); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_name)
			SELECT $1, 100 + n, 'otra-persona', 'user', $2, 'user', 'x' FROM generate_series(1, 20000) n`, projects[i], other); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `ANALYZE review_requests`); err != nil {
		t.Fatal(err)
	}
	app := dbtest.CloudPool(t, pool)
	params := store.ListMyChangeReviewRequestsParams{ProjectIds: projects[:], Me: me, Handle: "yo-misma", MaxRows: 100}
	in := rls.WithOrg(ctx, orgs[0])
	got, err := store.New(app).ListMyChangeReviewRequests(in, params)
	if err != nil {
		t.Fatal(err)
	}
	var txs []int64
	for _, r := range got {
		if r.ProjectID != projects[0] {
			t.Errorf("sale una petición de otra organización: %+v", r)
		}
		txs = append(txs, r.Tx)
	}
	slices.Sort(txs)
	if !slices.Equal(txs, []int64{1, 2}) {
		t.Errorf("salen %v, quería 1 y 2", txs)
	}
	if none, err := store.New(app).ListMyChangeReviewRequests(ctx, params); err != nil || len(none) != 0 {
		t.Errorf("sin organización: %v %v", none, err)
	}
	p := &plan{DBTX: app}
	_, _ = store.New(p).ListMyChangeReviewRequests(in, params)
	text := strings.Join(p.lines, "\n")
	for _, index := range []string{"review_requests_user_pending_idx", "review_requests_unlinked_idx"} {
		if !strings.Contains(text, index) {
			t.Errorf("no usa %s:\n%s", index, text)
		}
	}
}

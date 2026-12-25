package index_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// showRoto falla siempre para un proyecto de jig y contesta a los demás.
type showRoto string

func (s showRoto) Show(_ context.Context, project string, _ uint64) (jigd.Show, error) {
	if project == string(s) {
		return jigd.Show{}, errors.New("no contesta")
	}
	return jigd.Show{}, nil
}

// Un proyecto con muchas notas pendientes que no se pueden leer, y con los @N más altos, no deja sin las suyas a los demás.
func TestRefreshNotesReparteLaPasada(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	conNotas := func(_ int, rec map[string]any) { rec["has_notes"] = true }
	other := store.Project{}
	for _, c := range []struct {
		name    string
		changes int
	}{{"roto", 250}, {"sano", 3}} {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: c.name, Name: c.name, JigdProject: c.name, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := index.Refresh(ctx, q, fakeLogWith(t, c.changes, 0, conNotas), p); err != nil {
			t.Fatal(err)
		}
		other = p
	}
	done, err := index.RefreshNotes(ctx, pool, showRoto("roto"))
	if err != nil {
		t.Fatal(err)
	}
	var saved int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM trunk_notes WHERE project_id = $1", other.ID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if done != 3 || saved != 3 {
		t.Fatalf("miradas %d, guardadas del proyecto sano %d; esperaba 3 y 3", done, saved)
	}
}

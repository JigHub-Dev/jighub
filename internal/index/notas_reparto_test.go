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
type showRoto struct{ roto string }

func (s *showRoto) Show(_ context.Context, project string, _ uint64) (jigd.Show, error) {
	if project == s.roto {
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
	jd := &showRoto{roto: "roto"}
	notes := &index.Notes{Pool: pool, JD: jd}
	done, err := notes.Refresh(ctx)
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

	// Lo que no se pudo leer se vuelve a pedir; al contestar, todo; y completo, solo se miran los cambios nuevos.
	jd.roto = ""
	for range 2 { // 250, en tandas de 200
		if _, err := notes.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM trunk_notes").Scan(&saved); err != nil || saved != 253 {
		t.Fatalf("guardadas %d (%v); esperaba 253", saved, err)
	}
	if _, err := notes.Refresh(ctx); err != nil { // esta ve que no falta ninguna
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM trunk_notes WHERE tx <= 3"); err != nil {
		t.Fatal(err)
	}
	if n, err := notes.Refresh(ctx); err != nil || n != 0 {
		t.Fatalf("sin nada nuevo volvió a cruzar toda la historia: %d, %v", n, err)
	}
	if _, _, err := index.Refresh(ctx, q, fakeLogWith(t, 5, 0, conNotas), other); err != nil {
		t.Fatal(err)
	}
	if n, err := notes.Refresh(ctx); err != nil || n != 2 {
		t.Fatalf("de los dos cambios nuevos guardó %d, %v", n, err)
	}
}

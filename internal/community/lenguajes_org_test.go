package community_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

func TestLanguagesAmongCountsOnlyTheGivenProjects(t *testing.T) {
	e := newEnv(t)
	add := func(slug string, languages ...string) uuid.UUID {
		t.Helper()
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(e.ctx, `INSERT INTO project_facets (project_id, languages) VALUES ($1, $2)`, p.ID, languages); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	a := add("uno", "Rust", "Go")
	b := add("dos", "Go")
	add("fuera", "Zig")
	got, err := e.svc.LanguagesAmong(e.ctx, []uuid.UUID{a, b})
	if err != nil || !slices.Equal(got, []string{"Go", "Rust"}) {
		t.Fatalf("lenguajes: %v %v", got, err)
	}
	if got, err := e.svc.LanguagesAmong(e.ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("sin proyectos: %v %v", got, err)
	}
}

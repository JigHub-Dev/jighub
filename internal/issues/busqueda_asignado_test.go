package issues_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Con pocas asignaciones la búsqueda parte de ellas y con muchas recorre los issues: el resultado es el mismo, y cada
// organización ve solo lo suyo.
func TestBusquedaPorAsignadoConPocosYConMuchos(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	second, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.cp.OrgID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "ajena", Name: "Ajena"})
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: foreign.ID, Slug: "suyo", Name: "suyo", JigdProject: "suyo", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	add := func(project uuid.UUID, number int, title, state string, assignees ...string) {
		t.Helper()
		exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name, state, closed_at, close_reason)
			VALUES ($1, $2, $3, 'user', 'autora', $4, CASE WHEN $4 = 'closed' THEN now() END, CASE WHEN $4 = 'closed' THEN 'resolved' END)`,
			project, number, title, state)
		for _, a := range assignees {
			exec(`INSERT INTO issue_assignees (issue_id, name, kind, assigned_by) SELECT id, $3, 'person', 'x' FROM issues
				WHERE project_id = $1 AND number = $2`, project, number, a)
		}
	}
	add(e.cp.ID, 1, "uno", "open", "ana")
	add(e.cp.ID, 2, "dos", "closed", "ana")
	add(e.cp.ID, 3, "tres", "open", "beto")
	add(e.cp.ID, 4, "cuatro ñandú", "open", "ana", "beto")
	add(e.cp.ID, 5, "cinco ñandú", "open")
	add(e.cp.ID, 6, "seis", "open", "ANA")
	add(second.ID, 1, "vecino", "open", "ana")
	add(hidden.ID, 1, "ajeno", "open", "ana")

	app := dbtest.CloudPool(t, e.pool)
	q := store.New(app)
	svc := issues.New(app, q, conv.New(app, q), labels.New(q, conv.New(app, q)))
	own, other := rls.WithOrg(ctx, e.cp.OrgID), rls.WithOrg(ctx, foreign.ID)
	here := []conv.Project{e.cp}
	both := []conv.Project{e.cp, {ID: second.ID, OrgID: e.cp.OrgID, OrgSlug: e.cp.OrgSlug, Slug: "otro"}}

	check := func(c context.Context, ps []conv.Project, query string, closed int, open ...string) {
		t.Helper()
		parsed := issues.ParseQuery("is:open " + query)
		items, total, err := svc.SearchPage(c, ps, parsed, 0, 20)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, i := range items {
			got = append(got, i.Title)
		}
		slices.Sort(got)
		slices.Sort(open)
		if !slices.Equal(got, open) || total != len(open) {
			t.Errorf("%q: %v (total %d), quería %v", query, got, total, open)
		}
		nOpen, nClosed, err := svc.Counts(c, ps, parsed)
		if err != nil || nOpen != len(open) || nClosed != closed {
			t.Errorf("%q cuenta %d+%d, quería %d+%d: %v", query, nOpen, nClosed, len(open), closed, err)
		}
	}
	few := func() {
		t.Helper()
		check(own, here, "asignado:ana", 1, "uno", "cuatro ñandú", "seis")
		check(own, here, "asignado:AnA", 1, "uno", "cuatro ñandú", "seis")
		check(own, here, "asignado:ana,beto", 1, "uno", "tres", "cuatro ñandú", "seis")
		check(own, here, "asignado:carla", 0)
		check(own, here, "asignado:carla,beto", 0, "tres", "cuatro ñandú")
		check(own, here, "no:asignado", 0, "cinco ñandú")
		check(own, here, "asignado:*", 1, "uno", "tres", "cuatro ñandú", "seis")
		check(own, here, "asignado:ana ñandú", 0, "cuatro ñandú")
		check(other, here, "asignado:ana", 0)
	}
	few()
	check(own, both, "asignado:ana", 1, "uno", "cuatro ñandú", "seis", "vecino")
	// Una lista que junta proyectos de dos organizaciones trae los de las dos.
	mixed := []conv.Project{e.cp, {ID: hidden.ID, OrgID: foreign.ID, OrgSlug: "ajena", Slug: "suyo"}}
	check(rls.WithOrgs(ctx, e.cp.OrgID, foreign.ID), mixed, "asignado:ana", 1, "uno", "cuatro ñandú", "seis", "ajeno")

	// Con más asignaciones de las que la búsqueda toma de partida va por el otro camino, con lo mismo.
	exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name)
		SELECT $1, 100 + g, 'montón', 'user', 'autora' FROM generate_series(1, 1100) g`, second.ID)
	exec(`INSERT INTO issue_assignees (issue_id, name, kind, assigned_by)
		SELECT id, 'ana', 'person', 'x' FROM issues WHERE project_id = $1 AND number > 100`, second.ID)
	few()
	if open, closed, err := svc.Counts(own, both, issues.ParseQuery("asignado:ana")); err != nil || open != 1104 || closed != 1 {
		t.Errorf("con muchas: %d+%d, quería 1104+1: %v", open, closed, err)
	}
}

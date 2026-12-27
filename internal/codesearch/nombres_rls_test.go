package codesearch_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/codesearch"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// planDe es un store.DBTX que, en vez de ejecutar, guarda el plan de la consulta.
type planDe struct {
	store.DBTX
	text string
}

func (p *planDe) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := p.DBTX.Query(ctx, "EXPLAIN "+sql, args...)
	if err != nil {
		return nil, err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	p.text = strings.Join(lines, "\n")
	return nil, pgx.ErrNoRows
}

// Filtrar por autor o por asignado usa el nombre en minúsculas guardado y su índice, encuentra lo mismo que lower() y, con
// seguridad por filas, solo lo de la organización de quien pregunta, aunque pida también proyectos de otra: ni lo ve ni lo cuenta.
func TestFiltrosPorNombreConRLS(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	var orgs, projects [2]uuid.UUID
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i, slug := range []string{"una", "otra"} {
		if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name) VALUES ($1, $1) RETURNING id`, slug).Scan(&orgs[i]); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'p', 'p', $2) RETURNING id`,
			orgs[i], slug).Scan(&projects[i]); err != nil {
			t.Fatal(err)
		}
		// 1: la abrió Ana; 2: la tiene asignada ANA (se llamaba de otra forma al asignarla); el resto, de otra gente.
		exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name)
			SELECT $1, n, 'issue ' || n, 'user', CASE n WHEN 1 THEN 'Ana' ELSE 'Gente' || (n % 500) END FROM generate_series(1, 20000) n`, projects[i])
		exec(`INSERT INTO issue_assignees (issue_id, name, kind, assigned_by)
			SELECT id, CASE number WHEN 2 THEN 'antes' ELSE 'Gente' || (number % 500) END, 'person', 'x' FROM issues WHERE project_id = $1`, projects[i])
		exec(`UPDATE issue_assignees SET name = 'ANA' WHERE name = 'antes'`)
		exec(`INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_name)
			SELECT $1, n, 'propuesta ' || n, 1, 'user', 'x' FROM generate_series(1, 5000) n`, projects[i])
		exec(`INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name)
			SELECT id, 1, 1, 'x' FROM proposals WHERE project_id = $1`, projects[i])
		exec(`INSERT INTO proposal_assignees (project_id, number, name, kind, assigned_by)
			SELECT $1, n, CASE n WHEN 3 THEN 'aNa' ELSE 'Gente' || (n % 500) END, 'person', 'x' FROM generate_series(1, 5000) n`, projects[i])
	}
	exec(`ANALYZE`)
	app := dbtest.CloudPool(t, pool)
	q := store.New(app)
	both := projects[:]
	none := []string{}
	list := func(author, assignee string, authors, assignees []string) store.ListIssuesParams {
		return store.ListIssuesParams{ProjectIds: both, CrossReadable: []uuid.UUID{}, Author: author, Assignee: assignee,
			LabelNames: none, NotLabels: none, AnyLabels: none, AnyAuthors: authors, NotAuthors: none, AnyAssignees: assignees,
			NotAssignees: none, NotMilestones: none, MaxRows: 30}
	}
	count := func(author, assignee string, authors, assignees []string) store.CountIssuesFilteredParams {
		return store.CountIssuesFilteredParams{ProjectIds: both, CrossReadable: []uuid.UUID{}, Author: author, Assignee: assignee,
			LabelNames: none, NotLabels: none, AnyLabels: none, AnyAuthors: authors, NotAuthors: none, AnyAssignees: assignees,
			NotAssignees: none, NotMilestones: none}
	}
	in := rls.WithOrg(ctx, orgs[0])
	// Hay dos índices que empiezan por el nombre en minúsculas (con y sin organización): vale cualquiera.
	const porAsignado = "issue_assignees_name_key_"
	for name, c := range map[string]struct {
		author, assignee   string
		authors, assignees []string
		number             int32
		index              string
	}{
		"autor":            {author: "aNA", authors: none, assignees: none, number: 1, index: "issues_author_key_idx"},
		"varios autores":   {authors: []string{"ana", "nadie"}, assignees: none, number: 1, index: "issues_author_key_idx"},
		"asignado":         {assignee: "aNA", authors: none, assignees: none, number: 2, index: porAsignado},
		"varios asignados": {authors: none, assignees: []string{"ana", "nadie"}, number: 2, index: porAsignado},
	} {
		for who, v := range map[string]struct {
			ctx  context.Context
			want []int32
		}{"de la organización": {in, []int32{c.number}}, "sin organización": {ctx, nil}} {
			rows, err := q.ListIssues(v.ctx, list(c.author, c.assignee, c.authors, c.assignees))
			if err != nil {
				t.Fatal(name, err)
			}
			var got []int32
			for _, r := range rows {
				if r.ProjectID != projects[0] {
					t.Errorf("%s, %s: sale un issue de otra organización", name, who)
				}
				got = append(got, r.Number)
			}
			if !slices.Equal(got, v.want) {
				t.Errorf("%s, %s: salen %v, quería %v", name, who, got, v.want)
			}
			counted, err := q.CountIssuesFiltered(v.ctx, count(c.author, c.assignee, c.authors, c.assignees))
			if err != nil {
				t.Fatal(name, err)
			}
			var n int64
			for _, r := range counted {
				n += r.N
			}
			if n != int64(len(v.want)) {
				t.Errorf("%s, %s: cuenta %d, quería %d", name, who, n, len(v.want))
			}
		}
		p := &planDe{DBTX: app}
		_, _ = store.New(p).ListIssues(in, list(c.author, c.assignee, c.authors, c.assignees))
		if !strings.Contains(p.text, c.index) {
			t.Errorf("%s: la lista no usa %s:\n%s", name, c.index, p.text)
		}
	}
	for i, want := range []int{1, 0} {
		params := store.SearchProposalsParams{ProjectID: projects[i], Assignee: "ANA", LabelIds: []uuid.UUID{}, NotLabelIds: []uuid.UUID{}, MaxRows: 30}
		rows, err := q.SearchProposals(in, params)
		if err != nil || len(rows) != want {
			t.Errorf("propuestas asignadas del proyecto %d: %d %v, quería %d", i, len(rows), err, want)
		}
		if i == 0 {
			p := &planDe{DBTX: app}
			_, _ = store.New(p).SearchProposals(in, params)
			if !strings.Contains(p.text, "proposal_assignees_name_key_idx") {
				t.Errorf("las propuestas no usan el índice de asignados:\n%s", p.text)
			}
		}
	}
	for name, f := range map[string]codesearch.TicketFilter{
		"autor":    {Issues: true, Author: "aNA"},
		"asignado": {Issues: true, Assignee: "aNA"},
	} {
		hits, total, err := codesearch.Tickets(in, app, both, f, 0, 30)
		if err != nil || total != 1 || len(hits) != 1 || hits[0].Project != projects[0] {
			t.Errorf("búsqueda por %s: %v %d %v", name, hits, total, err)
		}
		if hits, _, err := codesearch.Tickets(ctx, app, both, f, 0, 30); err != nil || len(hits) != 0 {
			t.Errorf("búsqueda por %s sin organización: %v %v", name, hits, err)
		}
	}
}

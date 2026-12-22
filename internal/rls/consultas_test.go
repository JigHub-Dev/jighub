package rls_test

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Las consultas que miran la conversación de cada propuesta, issue o discusión comparan `subject_key = (SELECT x.number::text)`
// para que con RLS usen el índice. Aquí los tres proyectos repiten los mismos números: si una consulta perdiera el filtro por
// proyecto o por organización, las cifras se mezclarían.
func TestConsultasPorNumeroNoCruzanProyectosNiOrganizaciones(t *testing.T) {
	admin := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(admin)
	org := func(slug string) uuid.UUID {
		o, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		return o.ID
	}
	orgA, orgB := org("aaa"), org("bbb")
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// comentarios es cuántos lleva la #1 de cada tipo en ese proyecto; la última actividad es base + comentarios horas.
	proyecto := func(owner uuid.UUID, slug, visibility string, comentarios int) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: owner, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE projects SET listed = true, discussions_on = true WHERE id = $1`, p.ID)
		exec(`INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_name, created_at, updated_at)
			SELECT $1, n, 'Propuesta ' || n, 1, 'user', 'autora', $2::timestamptz, $2::timestamptz FROM generate_series(1, 2) n`, p.ID, base)
		exec(`INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, rev, 1, 'autora' FROM proposals WHERE project_id = $1`, p.ID)
		exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name) VALUES ($1, 1, $2, 'user', 'autora')`, p.ID, "Issue de "+slug)
		var category, label uuid.UUID
		if err := admin.QueryRow(ctx, `INSERT INTO discussion_categories (project_id, slug, name) VALUES ($1, 'general', 'General') RETURNING id`, p.ID).Scan(&category); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO discussions (project_id, number, category_id, title, author_name) VALUES ($1, 1, $2, $3, 'autora')`, p.ID, category, "Hilo de "+slug)
		if err := admin.QueryRow(ctx, `INSERT INTO labels (org_id, project_id, name, color) VALUES ($1, $2, 'buen primer cambio', '1f6feb') RETURNING id`, owner, p.ID).Scan(&label); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by) VALUES ($1, $2, 'issue', '1', 'x')`, label, p.ID)
		for _, kind := range []string{"proposal", "issue", "discussion"} {
			exec(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body, created_at)
				VALUES ($1, $2, '1', 'description', 'user', 'autora', $3, $4)`, p.ID, kind, "aguja de "+slug, base)
			for i := 1; i <= comentarios; i++ {
				exec(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body, created_at)
					VALUES ($1, $2, '1', 'comment', 'user', 'otra', 'respuesta', $3)`, p.ID, kind, base.Add(time.Duration(i)*time.Hour))
			}
		}
		return p
	}
	publico := proyecto(orgA, "publico", "public", 1)
	privado := proyecto(orgA, "privado", "private", 5)
	ajeno := proyecto(orgB, "ajeno", "public", 3)

	app := dbtest.CloudPool(t, admin)
	aq := store.New(app)
	inA, inB := rls.WithOrg(ctx, orgA), rls.WithOrg(ctx, orgB)
	buscar := func(c context.Context, p store.Project, review, sortBy, text string) []store.SearchProposalsRow {
		t.Helper()
		rows, err := aq.SearchProposals(c, store.SearchProposalsParams{ProjectID: p.ID, Review: review, Sort: sortBy, Text: text,
			LabelIds: []uuid.UUID{}, MaxRows: 25})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	cifras := func(rows []store.SearchProposalsRow) []string {
		out := []string{}
		for _, r := range rows {
			out = append(out, fmt.Sprintf("#%d %d comentarios, %dh, de %d", r.Number, r.CommentCount, int(r.ActivityAt.Time.Sub(base).Hours()), r.TotalCount))
		}
		return out
	}
	// Cada proyecto cuenta solo lo suyo, en cualquier orden.
	for _, c := range []struct {
		ctx context.Context
		p   store.Project
		n   int
	}{{inA, publico, 1}, {inA, privado, 5}, {inB, ajeno, 3}} {
		for _, order := range []string{"actividad", "comentadas"} {
			want := []string{fmt.Sprintf("#1 %d comentarios, %dh, de 2", c.n, c.n), "#2 0 comentarios, 0h, de 2"}
			if got := cifras(buscar(c.ctx, c.p, "", order, "")); !reflect.DeepEqual(got, want) {
				t.Errorf("%s por %s: %v, quiero %v", c.p.Slug, order, got, want)
			}
		}
		for review, want := range map[string]int32{"comentada": 1, "sin-revisar": 2} {
			if got := buscar(c.ctx, c.p, review, "", ""); len(got) != 1 || got[0].Number != want {
				t.Errorf("%s %s: %v", c.p.Slug, review, cifras(got))
			}
		}
		if got := buscar(c.ctx, c.p, "", "", "aguja de "+c.p.Slug); len(got) != 1 {
			t.Errorf("%s por su texto: %v", c.p.Slug, cifras(got))
		}
		rows, err := aq.ListOpenProposalActivity(c.ctx, c.p.ID)
		if err != nil || len(rows) != 2 || int(rows[0].LastActivity.Time.Sub(base).Hours()) != c.n {
			t.Errorf("actividad de %s: %+v %v", c.p.Slug, rows, err)
		}
	}
	if got := buscar(inA, publico, "", "", "aguja de privado"); len(got) != 0 {
		t.Errorf("el texto de otro proyecto no cuenta: %v", cifras(got))
	}
	// Otra organización, o ninguna, no ve nada.
	for name, c := range map[string]context.Context{"otra organización": inB, "sin contexto": ctx} {
		for _, p := range []store.Project{publico, privado} {
			if got := buscar(c, p, "", "", ""); len(got) != 0 {
				t.Errorf("%s ve %s: %v", name, p.Slug, cifras(got))
			}
			if rows, err := aq.ListOpenProposalActivity(c, p.ID); err != nil || len(rows) != 0 {
				t.Errorf("%s ve la actividad de %s: %d %v", name, p.Slug, len(rows), err)
			}
		}
	}

	svc := community.New(app, aq)
	// «Para empezar»: nunca el proyecto privado, ni siquiera con la organización que lo tiene.
	for _, c := range []struct {
		name string
		ctx  context.Context
		want []string
	}{
		{"mantenimiento", rls.Maintenance(ctx, "prueba"), []string{"ajeno 3 1", "publico 1 1"}},
		{"organización A", inA, []string{"publico 1 1"}},
		{"organización B", inB, []string{"ajeno 3 1"}},
		{"sin contexto", ctx, []string{}},
	} {
		res, err := svc.Starters(c.ctx, community.StarterQuery{Label: "buen primer cambio"})
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, it := range res.Items {
			got = append(got, fmt.Sprintf("%s %d %d", it.ProjectSlug, it.Comments, len(it.Labels)))
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("para empezar, %s: %v, quiero %v", c.name, got, c.want)
		}
	}

	// Discusiones: el extracto sale de la descripción del propio proyecto y lo privado no aparece aunque se pida.
	ids := []uuid.UUID{publico.ID, privado.ID, ajeno.ID}
	for _, c := range []struct {
		name string
		ctx  context.Context
		want []string
	}{
		{"mantenimiento", rls.Maintenance(ctx, "prueba"), []string{"ajeno: aguja de ajeno", "publico: aguja de publico"}},
		{"organización A", inA, []string{"publico: aguja de publico"}},
		{"organización B", inB, []string{"ajeno: aguja de ajeno"}},
		{"sin contexto", ctx, []string{}},
	} {
		hits, total, err := svc.SearchDiscussions(c.ctx, ids, nil, "aguja", 10)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, h := range hits {
			got = append(got, h.ProjectSlug+": "+h.Snippet)
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, c.want) || total != len(c.want) {
			t.Errorf("discusiones, %s: %v (%d), quiero %v", c.name, got, total, c.want)
		}
	}
}

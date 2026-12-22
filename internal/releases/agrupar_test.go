package releases_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/labels"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

func TestNotasAgrupadasPorEtiqueta(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	exec := func(sql string, a ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, a...); err != nil {
			t.Fatal(err)
		}
	}
	for tx, motive := range []string{"entrada nueva", "arreglo del cierre", "cambio interno", "suelto sin nada", "SECRETO-PROPUESTA"} {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx + 1), Parent: int64(tx), Kind: "land", Agent: "robot-a", Motive: motive, Folder: "f", LandedAt: pgtype.Timestamptz{Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	prop := func(n int, title string, tx int) {
		exec(`INSERT INTO proposals (project_id, number, title, state, base_tx, author_kind, author_id, author_name, merged_tx)
			VALUES ($1, $2, $3, 'merged', 0, 'user', $4, 'ana', $5)`, p.ID, n, title, ana.ID, tx)
	}
	prop(1, "Pantalla de entrada", 1)
	prop(2, "SECRETO-PROPUESTA", 5)
	exec(`INSERT INTO issues (project_id, number, title, state, close_reason, author_kind, author_name) VALUES ($1, 7, 'No cierra', 'closed', 'resolved', 'user', 'ana')`, p.ID)
	exec(`INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, state) VALUES ($1, $1, 7, 2, 'fixes', 'closed')`, p.ID)
	exec(`WITH c AS (INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
			VALUES ($1, 'proposal', '2', 'description', 'user', 'ana', 'x') RETURNING id)
		INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		SELECT $1, 'proposal', '2', 'hidden', c.id, 'mod' FROM c`, p.ID)

	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	ls := labels.New(q, conv.New(pool, q))
	label := func(name string, on ...[2]string) {
		t.Helper()
		l, err := ls.Create(ctx, cp, false, labels.Input{Name: name, Color: "111111"})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range on {
			exec(`INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by) VALUES ($1, $2, $3, $4, 'ana')`, l.ID, p.ID, s[0], s[1])
		}
	}
	label("novedad", [2]string{"proposal", "1"})
	label("fallo", [2]string{"issue", "7"})
	label("interno", [2]string{"land", "3"})
	label("etiqueta-oculta", [2]string{"proposal", "2"})

	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), ls, t.TempDir())
	by := authz.ActorOf(ana)
	if _, err := svc.SaveNoteRules(ctx, p, by, releases.NoteRules{
		Sections: releases.ParseNoteSections("Lo nuevo = novedad\nArreglado = fallo\nNo debe salir = etiqueta-oculta\n"),
		Exclude:  releases.ParseNoteExclude("Interno"),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.GenerateNotes(ctx, p, releases.NotesRequest{Tip: 5})
	if err != nil {
		t.Fatal(err)
	}
	md := got.Markdown
	for _, bad := range []string{"SECRETO", "No debe salir", "cambio interno"} {
		if strings.Contains(md, bad) {
			t.Errorf("no debía salir %q:\n%s", bad, md)
		}
	}
	if got.Excluded != 1 {
		t.Errorf("excluidos: %d", got.Excluded)
	}
	order := []int{strings.Index(md, "### Lo nuevo"), strings.Index(md, "Pantalla de entrada"), strings.Index(md, "### Arreglado"), strings.Index(md, "No cierra"),
		strings.Index(md, "arreglo del cierre"), strings.Index(md, "### Otros"), strings.Index(md, "suelto sin nada")}
	if slices.Contains(order, -1) || !slices.IsSorted(order) {
		t.Errorf("orden %v:\n%s", order, md)
	}

	// Sin nada que repartir, los apartados de siempre.
	if _, err := svc.SaveNoteRules(ctx, p, by, releases.NoteRules{Sections: []releases.NoteSection{{Title: "Nada", Labels: []string{"no-existe"}}}}); err != nil {
		t.Fatal(err)
	}
	plain, err := svc.GenerateNotes(ctx, p, releases.NotesRequest{Tip: 5})
	if err != nil || strings.Contains(plain.Markdown, "### Otros") || !strings.Contains(plain.Markdown, "### Propuestas") {
		t.Errorf("sin secciones: %v\n%s", err, plain.Markdown)
	}
}

func TestCleanNoteRules(t *testing.T) {
	got, err := releases.CleanNoteRules(releases.NoteRules{Sections: releases.ParseNoteSections("tipo: bug, Tipo: Bug\n\n"), Exclude: []string{" a ", "A", ""}})
	if err != nil || len(got.Sections) != 1 || got.Sections[0].Title != "tipo: bug" || len(got.Sections[0].Labels) != 1 || len(got.Exclude) != 1 {
		t.Fatalf("limpio: %+v %v", got, err)
	}
	for _, bad := range []string{"Otros = bug", "A = x\na = y", "Vacía =", strings.Repeat("t", releases.MaxSectionTitle+1) + " = bug"} {
		if _, err := releases.CleanNoteRules(releases.NoteRules{Sections: releases.ParseNoteSections(bad)}); !releases.IsUserError(err) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := releases.CleanNoteRules(releases.NoteRules{Sections: make([]releases.NoteSection, releases.MaxNoteSections+1)}); !releases.IsUserError(err) {
		t.Errorf("tope de secciones: %v", err)
	}
}

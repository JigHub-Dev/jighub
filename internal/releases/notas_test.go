package releases_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Las notas las lee cualquiera que vea el proyecto: nada de lo que hay en otro proyecto, de lo que la moderación ocultó ni de un
// borrador puede acabar en ellas.
func TestGenerateNotesNoFiltraNada(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	otro, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "private"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	exec := func(sql string, a ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, a...); err != nil {
			t.Fatal(err)
		}
	}
	add := func(tx int64, kind, motive string, of *int64) {
		t.Helper()
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: kind, OfTx: of, Agent: "robot-a", Motive: motive, Folder: "f", LandedAt: pgtype.Timestamptz{Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	add(1, "land", "base", nil)
	add(2, "land", "unir: entrada", nil)
	add(3, "land", "unir: SECRETO-PROPUESTA", nil)
	add(4, "land", "arreglo <img src=x> suelto", nil)
	add(5, "land", "esto se deshizo", nil)
	five := int64(5)
	add(6, "revert", "reversión de @5", &five)

	prop := func(n int, title string, tx int) {
		exec(`INSERT INTO proposals (project_id, number, title, state, base_tx, author_kind, author_id, author_name, merged_tx)
			VALUES ($1, $2, $3, 'merged', 0, 'user', $4, 'ana', $5)`, p.ID, n, title, ana.ID, tx)
	}
	prop(1, "Pantalla de [entrada](http://malo.example)", 2)
	prop(2, "SECRETO-PROPUESTA", 3)
	issue := func(pr store.Project, n int, title string) {
		exec(`INSERT INTO issues (project_id, number, title, state, close_reason, author_kind, author_name) VALUES ($1, $2, $3, 'closed', 'resolved', 'user', 'ana')`, pr.ID, n, title)
	}
	link := func(land, of store.Project, n, tx int) {
		exec(`INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, state) VALUES ($1, $2, $3, $4, 'fixes', 'closed')`, land.ID, of.ID, n, tx)
	}
	issue(p, 1, "No se puede entrar")
	link(p, p, 1, 2)
	issue(p, 2, "SECRETO-OCULTO")
	link(p, p, 2, 4)
	issue(otro, 1, "SECRETO-AJENO")
	link(p, otro, 1, 4)
	issue(p, 3, "SECRETO-DE-OTRO-TRONCO") // lo cerró el @4 de otro proyecto: su numeración no es la de aquí
	link(otro, p, 3, 4)
	hide := func(kind, key string) {
		exec(`WITH c AS (INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
				VALUES ($1, $2, $3, 'description', 'user', 'ana', 'SECRETO-TEXTO') RETURNING id)
			INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
			SELECT $1, $2, $3, 'hidden', c.id, 'mod' FROM c`, p.ID, kind, key)
	}
	hide("proposal", "2")
	hide("issue", "2")

	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), nil, t.TempDir())
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	if _, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: "v1", Tx: 1, Publish: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: "secreto-borrador", Tx: 2}); err != nil {
		t.Fatal(err)
	}

	got, err := svc.GenerateNotes(ctx, p, releases.NotesRequest{Tip: 6, Link: "https://x.example/equipo/app"})
	if err != nil {
		t.Fatal(err)
	}
	md := got.Markdown
	if got.PrevTag != "v1" || got.Tx != 6 || got.Truncated {
		t.Fatalf("rango: %+v", got)
	}
	for _, bad := range []string{"SECRETO", "secreto", "esto se deshizo", "<img", "#2]"} {
		if strings.Contains(md, bad) {
			t.Errorf("no debía salir %q:\n%s", bad, md)
		}
	}
	for _, want := range []string{"## Qué trae desde v1", `Pantalla de \[entrada\](http://malo.example)`, "[#1](https://x.example/equipo/app/propuestas/1)",
		"No se puede entrar", "[#1](https://x.example/equipo/app/issues/1)", "arreglo &lt;img src=x&gt; suelto", "[@4](https://x.example/equipo/app/cambio/4)", "Autores: ana, robot-a"} {
		if !strings.Contains(md, want) {
			t.Errorf("falta %q:\n%s", want, md)
		}
	}
	// Desde un borrador o desde algo que no es anterior no se genera, y un borrador responde como lo que no existe.
	_, errDraft := svc.GenerateNotes(ctx, p, releases.NotesRequest{Tip: 6, Since: "secreto-borrador"})
	_, errNone := svc.GenerateNotes(ctx, p, releases.NotesRequest{Tip: 6, Since: "no-existe"})
	if !releases.IsUserError(errDraft) || !releases.IsUserError(errNone) || strings.Replace(errDraft.Error(), "secreto-borrador", "no-existe", 1) != errNone.Error() {
		t.Fatalf("borrador e inexistente: %v / %v", errDraft, errNone)
	}
	if _, err := svc.GenerateNotes(ctx, p, releases.NotesRequest{Tip: 6, Tx: 1, Since: "v1"}); !releases.IsUserError(err) {
		t.Fatalf("desde la misma: %v", err)
	}
	// Quien entra algo por primera vez se dice aparte; quien ya había entrado antes de la versión anterior, no.
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 7, Parent: 6, Kind: "land", Agent: "nueva", Motive: "primer arreglo", Folder: "f", LandedAt: pgtype.Timestamptz{Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if got, err = svc.GenerateNotes(ctx, p, releases.NotesRequest{Tip: 7, Since: "v1"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Markdown, "Gracias a quien contribuye por primera vez: ana, nueva\n") {
		t.Errorf("falta quien entra por primera vez:\n%s", got.Markdown)
	}
}

func TestAppendNotes(t *testing.T) {
	if got, ok := releases.AppendNotes("A mano.\r\n", "## Qué trae\n"); !ok || got != "A mano.\n\n## Qué trae\n" {
		t.Fatalf("detrás de lo escrito: %q %v", got, ok)
	}
	if got, ok := releases.AppendNotes("A mano.\n\n## Qué trae", "## Qué trae\n"); !ok || got != "A mano.\n\n## Qué trae" {
		t.Fatalf("no se repite: %q", got)
	}
	if got, ok := releases.AppendNotes(strings.Repeat("a", releases.MaxNotes-3), "## Qué trae"); ok || len(got) != releases.MaxNotes-3 {
		t.Fatalf("si no caben, se queda lo escrito: %v", ok)
	}
}

package releases_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/labels"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

func TestSugerirSiguienteVersion(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	add := func(tx int64, kind, motive string, of *int64) {
		t.Helper()
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: kind, OfTx: of, Agent: "robot-a", Motive: motive, Folder: "f", LandedAt: pgtype.Timestamptz{Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	ls := labels.New(q, conv.New(pool, q))
	label := func(name, tx string) {
		t.Helper()
		l, err := ls.Create(ctx, cp, false, labels.Input{Name: name, Color: "111111"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by) VALUES ($1, $2, 'land', $3, 'ana')`, l.ID, p.ID, tx); err != nil {
			t.Fatal(err)
		}
	}
	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), ls, t.TempDir())
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}
	suggest := func(tip uint64) releases.NextVersion {
		t.Helper()
		got, err := svc.SuggestVersion(ctx, p, releases.NotesRequest{Tip: tip})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	add(1, "land", "base", nil)
	if got := suggest(1); got.Tag != "v0.1.0" || got.Level != "primera" {
		t.Fatalf("la primera: %+v", got)
	}
	if _, err := svc.Create(ctx, p, cp, who, 1, releases.Input{Tag: "v1.2.0", Tx: 1, Publish: true}); err != nil {
		t.Fatal(err)
	}
	if got := suggest(1); got.Tag != "" || got.Why == "" {
		t.Errorf("sin cambios: %+v", got)
	}

	add(2, "land", "un arreglo", nil)
	if got := suggest(2); got.Tag != "v1.2.1" || got.Level != "parche" || got.Unlabeled != 1 {
		t.Errorf("parche: %+v", got)
	}
	add(3, "land", "una pantalla", nil)
	label("mejora", "3")
	got := suggest(3)
	if got.Tag != "v1.3.0" || got.Level != "menor" || len(got.Deciding) != 1 || got.Deciding[0].Tx != 3 {
		t.Errorf("menor: %+v", got)
	}
	add(4, "land", "cambia la API", nil)
	label("incompatible", "4")
	if got := suggest(4); got.Tag != "v2.0.0" || got.Level != "mayor" || got.DecidingTotal != 1 {
		t.Errorf("mayor: %+v", got)
	}
	four := int64(4)
	add(5, "revert", "reversión de @4", &four)
	if got := suggest(5); got.Tag != "v1.3.0" {
		t.Errorf("lo revertido no cuenta: %+v", got)
	}
	// Un borrador ya tiene ese número: se propone el siguiente libre y no se crea nada.
	if _, err := svc.Create(ctx, p, cp, who, 5, releases.Input{Tag: "v1.3.0", Tx: 5}); err != nil {
		t.Fatal(err)
	}
	if got := suggest(5); got.Tag != "v1.4.0" || len(got.Warnings) == 0 {
		t.Errorf("número cogido: %+v", got)
	}
}

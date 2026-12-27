package releases_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/codesearch"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Lo subido con jig, que el índice guarda como `import`, sale en lo que trae una versión y en la búsqueda por tipo, agente y
// fecha del origen; su aviso de motivo sin publicar no cuenta como texto.
func TestDeclaredInReleaseAndSearch(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	day := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	add := func(tx int64, agent, motive string, of *int64) {
		row := store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "import", OfTx: of, Agent: agent, Motive: motive,
			Folder: "f", LandedAt: pgtype.Timestamptz{Time: day, Valid: true}}
		if tx > 1 {
			row.DeclaredAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
		}
		if err := q.UpsertTrunkRecord(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	three := int64(3)
	add(1, "jigd", "importado", nil)
	add(2, "lucia", "motivo no publicado", nil)
	add(3, "lucia", "exportar csv", nil)
	add(4, "lucia", "reversión de @3", &three)
	// La historia subida desde git (sin fecha declarada) también cuenta en una versión.
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 5, Parent: 4, Kind: "import", Agent: "ana", Motive: "desde git",
		Task: jigd.UploadTask, Folder: "f", LandedAt: pgtype.Timestamptz{Time: day, Valid: true}}); err != nil {
		t.Fatal(err)
	}

	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), nil, t.TempDir())
	sum, err := svc.Summarize(ctx, p, conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}, 0, 4)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Total != 1 || len(sum.Tasks) != 1 || len(sum.Undone) != 1 {
		t.Fatalf("resumen: %+v", sum)
	}
	if fromGit, err := svc.Summarize(ctx, p, conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}, 4, 5); err != nil || fromGit.Total != 1 {
		t.Errorf("subido desde git: %+v, %v", fromGit, err)
	}
	it := sum.Tasks[0].Items[0]
	if it.Tx != 2 || it.Agent != "lucia" || !it.Declared || it.At == nil || !it.At.Equal(day) {
		t.Errorf("declarado: %+v", it)
	}
	if u := sum.Undone[0]; u.Tx != 3 || u.UndoneBy != 4 || !u.Declared {
		t.Errorf("deshecho: %+v", u)
	}

	found := func(query string) []int64 {
		f, err := codesearch.ParseChanges(query)
		if err != nil {
			t.Fatal(err)
		}
		list, err := codesearch.ProjectChanges(ctx, pool, p.ID, f, 0, 0, nil, 10)
		if err != nil {
			t.Fatal(err)
		}
		var txs []int64
		for _, c := range list {
			txs = append(txs, c.Tx)
		}
		return txs
	}
	for query, want := range map[string][]int64{
		"tipo:cambio agente:lucia desde:2026-11-01 hasta:2026-11-30": {3, 2},
		"tipo:reversión": {4},
		"publicado":      nil,
	} {
		if got := found(query); !slices.Equal(got, want) {
			t.Errorf("%q: %v, quería %v", query, got, want)
		}
	}
}

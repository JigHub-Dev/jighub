package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// rebuilt son las cachés de lo leído de jig que se borran al decidir el enlace de una fila.
var rebuilt = []string{"trunk_index", "trunk_index_state", "trunk_counts", "path_touch", "path_current", "blame_cache", "move_diff_cache", "symbol_file", "symbol_def",
	"code_file", "code_index_state", "project_gallery", "project_facets", "project_figures",
	"deps_state", "deps_file", "deps_package"}

// fillRead guarda una fila en cada caché, como lo harían los trabajos que leen jig.
func fillRead(t *testing.T, e *env, id uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: id, Tx: 1, Kind: "land", Agent: "a", Motive: "fixes #1", Files: 1,
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}))
	must(e.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: id, IndexedTip: 1}))
	must(e.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: id, Tx: 1, Touches: []byte(`[{"path":"SECRETO.md","op":"add","size":1}]`)}))
	must(e.q.PutBlame(ctx, store.PutBlameParams{ProjectID: id, Path: "SECRETO.md", Tx: 1, NLines: 1, Runs: []byte(`[]`), RenamedFrom: []string{}}))
	_, perr := e.q.PutMoveDiff(ctx, store.PutMoveDiffParams{ProjectID: id, Scope: "web", Tx: 1, Path: "SECRETO.md", Data: []byte("secreto")})
	must(perr)
	must(e.q.SymbolIndexFile(ctx, store.SymbolIndexFileParams{ProjectID: id, Path: "secreto.go", Tx: 1, Lang: "go", NSymbols: 1, Words: []string{"secreto"},
		Defs: []byte(`[{"ord":0,"name":"Secreto","kind":"func","line":1,"col":1,"scope":"","sig":""}]`)}))
	_, err := e.pool.Exec(ctx, `INSERT INTO code_file (project_id, hash, content, size) VALUES ($1, 'h', 'secreto', 7) ON CONFLICT DO NOTHING`, id)
	must(err)
	_, err = e.pool.Exec(ctx, `INSERT INTO code_index_state (project_id, tx) VALUES ($1, 1) ON CONFLICT (project_id) DO NOTHING`, id)
	must(err)
	must(e.q.UpsertProjectGallery(ctx, store.UpsertProjectGalleryParams{ProjectID: id, Summary: "secreto", Tip: 1}))
	must(e.q.UpsertProjectFacets(ctx, store.UpsertProjectFacetsParams{ProjectID: id, Tip: 1, Languages: []string{"Go"}, License: "MIT"}))
	must(e.q.RefreshProjectFigures(ctx, id))
	for _, sql := range []string{
		`INSERT INTO deps_state (project_id, tx) VALUES ($1, 1) ON CONFLICT DO NOTHING`,
		`INSERT INTO deps_file (project_id, path, tx) VALUES ($1, 'go.sum', 1) ON CONFLICT DO NOTHING`,
		`INSERT INTO deps_package (project_id, path, ecosystem, name, version, direct, dev, since_tx)
			VALUES ($1, 'go.sum', 'Go', 'secreto', '1.0.0', true, false, 1) ON CONFLICT DO NOTHING`,
		`INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, first_tx, dismissed_at, dismiss_reason)
			VALUES ($1, 'Go', 'secreto', '1.0.0', 'GO-1', 1, now(), 'no llamamos a eso') ON CONFLICT DO NOTHING`,
	} {
		_, err := e.pool.Exec(ctx, sql, id)
		must(err)
	}
}

func countRows(t *testing.T, e *env, table string, id uuid.UUID) (n int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), fmt.Sprintf("SELECT count(*) FROM %s WHERE project_id = $1", table), id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Desligar solo con la consulta, como la versión anterior: la base borra lo leído y descarta lo que un trabajo escriba después.
func TestDesligadaNoConservaNiRecibeLoLeidoDeJig(t *testing.T) {
	e, sink, p := recreated(t)
	ctx := context.Background()
	fillRead(t, e, p.ID)
	link := func(rel, when string) {
		t.Helper()
		if err := e.q.InsertIssueLandLink(ctx, store.InsertIssueLandLinkParams{ProjectID: p.ID, IssueProjectID: p.ID, IssueNumber: 1, Tx: 1, Rel: rel, CloseWhen: when}); err != nil {
			t.Fatal(err)
		}
	}
	link("fixes", "verde")
	link("refs", "previo")
	// RefreshProjectFigures no lleva guarda: solo cuenta lo que queda en la base.
	for _, table := range rebuilt {
		if countRows(t, e, table, p.ID) == 0 {
			t.Fatalf("%s: la prueba no llenó la tabla", table)
		}
	}
	if countRows(t, e, "deps_alert", p.ID) != 1 {
		t.Fatal("deps_alert: la prueba no llenó la tabla")
	}
	name := "reemplazado-" + p.ID.String()
	if n, err := e.q.UnlinkProject(ctx, store.UnlinkProjectParams{ID: p.ID, OldName: "web", NewName: name}); err != nil || n != 1 {
		t.Fatalf("desligar: %d %v", n, err)
	}
	for _, table := range rebuilt {
		if n := countRows(t, e, table, p.ID); n != 0 {
			t.Errorf("%s: quedan %d filas al desligar", table, n)
		}
	}
	if n := countRows(t, e, "deps_alert", p.ID); n != 0 {
		t.Errorf("deps_alert: quedan %d filas al desligar", n)
	}
	// Los `fixes` pendientes se conservan: al volver a enlazar, el índice no mira otra vez esos @N.
	if n := countRows(t, e, "issue_land_links", p.ID); n != 2 {
		t.Errorf("enlaces de issues al desligar: %d", n)
	}

	// El trabajo que venía de antes escribe ahora.
	fillRead(t, e, p.ID)
	for _, table := range rebuilt {
		if table == "project_figures" {
			continue
		}
		if n := countRows(t, e, table, p.ID); n != 0 {
			t.Errorf("%s: se guardó en una fila desligada", table)
		}
	}
	if err := e.q.InsertTokenAuthorship(ctx, store.InsertTokenAuthorshipParams{ProjectID: p.ID, Tx: 1, AuthorID: &e.reader.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.RecordVerifyRun(ctx, store.RecordVerifyRunParams{ProjectID: p.ID, RunMs: sink.created + 1, Ok: true, Scope: "full", Tip: 1}); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"change_authorship", "verify_runs", "deps_alert"} {
		if n := countRows(t, e, table, p.ID); n != 0 {
			t.Errorf("%s: se guardó en una fila desligada", table)
		}
	}
	event := func(kind string) error {
		_, err := e.q.InsertHubEvent(ctx, store.InsertHubEventParams{ProjectID: &p.ID, Kind: kind, Title: "secreto", Data: []byte("{}"), DedupeKey: kind + ":" + p.ID.String()})
		return err
	}
	for _, kind := range accounts.JigEvents {
		if err := event(kind); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("evento %s en una fila desligada: %v", kind, err)
		}
	}
	if err := event("issue.opened"); err != nil {
		t.Errorf("los eventos que no salen de jig se siguen guardando: %v", err)
	}

	// Al volver a enlazar se guarda otra vez.
	if n, err := e.q.ReleaseProject(ctx, store.ReleaseProjectParams{ID: p.ID, JigdProject: "web", CreatedMs: sink.created}); err != nil || n != 1 {
		t.Fatalf("enlazar: %d %v", n, err)
	}
	fillRead(t, e, p.ID)
	if countRows(t, e, "path_touch", p.ID) != 1 {
		t.Error("una fila enlazada no guarda sus rutas")
	}
}

// Salir de la duda sin desligar también rehace las cachés: mientras tanto se pudo leer el otro proyecto de jig.
func TestSalirDeLaDudaRehaceLasCaches(t *testing.T) {
	e, sink, p := recreated(t)
	ctx := context.Background()
	fillRead(t, e, p.ID)
	if n, err := e.q.ReleaseProject(ctx, store.ReleaseProjectParams{ID: p.ID, JigdProject: "web", CreatedMs: sink.created}); err != nil || n != 1 {
		t.Fatalf("enlazar: %d %v", n, err)
	}
	for _, table := range rebuilt {
		if n := countRows(t, e, table, p.ID); n != 0 {
			t.Errorf("%s: quedan %d filas al salir de la duda", table, n)
		}
	}
	// «Es el mismo proyecto»: los avisos se quedan, con el motivo que escribió una persona.
	var reason string
	if err := e.pool.QueryRow(ctx, `SELECT dismiss_reason FROM deps_alert WHERE project_id = $1`, p.ID).Scan(&reason); err != nil || reason != "no llamamos a eso" {
		t.Errorf("el aviso descartado no se conservó: %q %v", reason, err)
	}
}

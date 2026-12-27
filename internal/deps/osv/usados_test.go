package osv

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Solo se descarga lo que usa algún proyecto (de cualquier organización) o se pide, y lo que deja de usarse se quita con
// margen, no al momento.
func TestSoloGuardaLoQueSeUsa(t *testing.T) {
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	ctx := rls.Maintenance(context.Background(), "prueba")
	npm := zipOf(t, map[string]string{"a.json": record("GHSA-a", "uno", "1.2.0")})
	fake := newFakeOSV(t, npm)
	s := NewSyncer(app, Config{URL: fake.URL, Dir: t.TempDir()})

	var org, project uuid.UUID
	if err := admin.QueryRow(ctx, `INSERT INTO organizations (slug, name) VALUES ('organizacion', 'O') RETURNING id`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'p', 'p', 'p') RETURNING id`, org).Scan(&project); err != nil {
		t.Fatal(err)
	}
	sql := func(q string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run := func(want []string, wantAsked []string, wantAdded []string) {
		t.Helper()
		fake.mu.Lock()
		fake.asked = nil
		fake.mu.Unlock()
		added, err := s.SyncStale(ctx, 23*time.Hour, want)
		if err != nil {
			t.Fatal(err)
		}
		var asked []string
		for _, a := range fake.asked {
			asked = append(asked, strings.TrimSuffix(strings.TrimPrefix(a, "GET /"), "/all.zip"))
		}
		if !slices.Equal(asked, wantAsked) || !slices.Equal(added, wantAdded) {
			t.Fatalf("se pidió %v y se añadió %v; quiero %v y %v", asked, added, wantAsked, wantAdded)
		}
	}
	stored := func() (ecos []string, rows int) {
		t.Helper()
		done, err := New(store.New(app)).Synced(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for e := range done {
			ecos = append(ecos, e)
		}
		slices.Sort(ecos)
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM osv_affected`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return ecos, rows
	}

	run(nil, nil, nil) // nadie usa nada: no se descarga
	sql(`INSERT INTO deps_file (project_id, path, ecosystem, tx, packages) VALUES ($1, 'package-lock.json', 'npm', 1, 3)`, project)
	run(nil, []string{NPM}, []string{NPM})
	run(nil, nil, nil)

	fake.set(zipOf(t, map[string]string{"g.json": strings.Replace(record("GO-1", "x/y", "1.2.0"), `"npm"`, `"Go"`, 1)}))
	run([]string{Go}, []string{Go}, []string{Go}) // lo pedido llega sin que ningún tronco lo use

	sql(`DELETE FROM deps_file`)
	run(nil, nil, nil)
	if ecos, rows := stored(); len(ecos) != 2 || rows != 2 {
		t.Fatalf("recién dejado de usar se conserva: %v, %d filas", ecos, rows)
	}
	sql(`UPDATE osv_sync SET synced_at = now() - interval '8 days' WHERE ecosystem = 'npm'`)
	run(nil, nil, nil)
	if ecos, rows := stored(); !slices.Equal(ecos, []string{Go}) || rows != 1 {
		t.Fatalf("pasado el margen se quita solo lo de npm: %v, %d filas", ecos, rows)
	}
}

package deps

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/dbtest"
	"jighub/internal/deps/lockfile"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

type leidos struct{ rutas []string }

func (l *leidos) ReadFile(_ context.Context, _ string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	l.rutas = append(l.rutas, path)
	return []byte("x"), jigd.CatInfo{}, nil
}

// Con seguridad por filas, los manifiestos por patrón salen de su índice parcial, y cada organización sigue viendo solo los
// suyos: las mismas rutas que sin la condición del índice, y ninguna de las de otra.
func TestManifiestosPorIndiceConRLS(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	manifiestos := []string{"package.json", "a/go.mod", "b/App.csproj", "b/Lib.vbproj", "b/Lib.fsproj", "c/requirements-dev.txt",
		"d/libs.versions.toml", "e/caja.gemspec", "pom.xml"}
	var orgs [2]uuid.UUID
	var projects [2]store.Project
	for i, slug := range []string{"una", "otra"} {
		if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name) VALUES ($1, $1) RETURNING id`, slug).Scan(&orgs[i]); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'p', 'p', $2) RETURNING id`,
			orgs[i], slug).Scan(&projects[i].ID); err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, m := range manifiestos {
			paths = append(paths, slug+"/"+m)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO path_current (project_id, path, name_lower, tx, live, size)
			SELECT $1::uuid, p, lower(regexp_replace(p, '^.*/', '')), 1, true, 1 FROM unnest($2::text[]) p
			UNION ALL SELECT $1::uuid, 'src/f' || i || '.go', 'f' || i || '.go', 1, true, 1 FROM generate_series(1, 5000) i`,
			projects[i].ID, paths); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `ANALYZE path_current`); err != nil {
		t.Fatal(err)
	}
	app := dbtest.CloudPool(t, pool)
	s := &Service{Pool: app}
	for name, read := range map[string]func(context.Context, Reader, store.Project) error{
		"Manifests": func(ctx context.Context, r Reader, p store.Project) error {
			_, _, err := s.Manifests(ctx, r, p)
			return err
		},
		"Published": func(ctx context.Context, r Reader, p store.Project) error {
			_, _, err := s.Published(ctx, r, p)
			return err
		},
		"mapManifests": func(ctx context.Context, r Reader, p store.Project) error {
			budget := 1 << 20
			_, _, _, err := s.mapManifests(ctx, r, p, &budget, 100)
			return err
		},
	} {
		own := &leidos{}
		if err := read(rls.WithOrg(ctx, orgs[0]), own, projects[0]); err != nil {
			t.Fatal(name, err)
		}
		if len(own.rutas) < 5 || slices.ContainsFunc(own.rutas, func(p string) bool { return !strings.HasPrefix(p, "una/") }) {
			t.Errorf("%s, la suya: %v", name, own.rutas)
		}
		for quien, c := range map[string]context.Context{"otra organización": rls.WithOrg(ctx, orgs[0]), "sin organización": ctx} {
			ajena := &leidos{}
			if err := read(c, ajena, projects[1]); err != nil {
				t.Fatal(name, err)
			}
			if len(ajena.rutas) != 0 {
				t.Errorf("%s, %s: leyó %v", name, quien, ajena.rutas)
			}
		}
	}
	// La condición del índice no quita ni pone filas, y con ella PostgreSQL lo usa.
	const head = `SELECT path FROM path_current WHERE project_id = $1 AND live AND (name_lower = ANY($2::text[]) OR (`
	nueva := head + lockfile.PorPatron + ` AND name_lower LIKE ANY($3::text[]))) ORDER BY path`
	antes := head + `name_lower LIKE ANY($3::text[]))) ORDER BY path`
	in := rls.WithOrg(ctx, orgs[0])
	for i, want := range []int{9, 0} {
		var got [2][]string
		for j, q := range []string{antes, nueva} {
			rows, err := app.Query(in, q, projects[i].ID, lockfile.Manifests, append(slices.Clone(lockfile.ManifestPatterns), "%.gemspec"))
			if err != nil {
				t.Fatal(err)
			}
			if got[j], err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
				t.Fatal(err)
			}
		}
		if len(got[0]) != want || !slices.Equal(got[0], got[1]) {
			t.Errorf("proyecto %d: antes %v, ahora %v", i, got[0], got[1])
		}
	}
	rows, err := app.Query(in, "EXPLAIN "+nueva, projects[0].ID, lockfile.Manifests, lockfile.ManifestPatterns)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(plan, "\n"), "path_current_manifiestos") {
		t.Errorf("no usa el índice de manifiestos:\n%s", strings.Join(plan, "\n"))
	}
}

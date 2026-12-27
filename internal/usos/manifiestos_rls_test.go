package usos

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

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

// Los patrones de manifiestos solo encuentran lo que cabe en la condición del índice parcial (lockfile.PorPatron), que va
// delante de cada LIKE: uno nuevo que no quepa dejaría de encontrarse sin avisar.
func TestPatronesDeManifiestosCabenEnSuIndice(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	likes := append([]string{"requirements%.txt", "%.gemspec"}, lockfile.ManifestPatterns...)
	for _, f := range families {
		likes = append(likes, f.like...)
	}
	for _, like := range likes {
		for _, with := range []string{"", "x", "-a.b"} {
			name := strings.ReplaceAll(like, "%", with)
			var fits bool
			if err := pool.QueryRow(ctx, `SELECT `+lockfile.PorPatron+` FROM (SELECT $1::text AS name_lower) t`, name).Scan(&fits); err != nil {
				t.Fatal(err)
			}
			if !fits {
				t.Errorf("%q (de %q) no cabe en lockfile.PorPatron", name, like)
			}
		}
	}
}

// La búsqueda de usos lee los manifiestos de un proyecto de la organización de quien pregunta, y ninguno de uno de otra.
func TestManifiestosDeUsosConRLS(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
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
		if _, err := pool.Exec(ctx, `INSERT INTO path_current (project_id, path, name_lower, tx, live, size)
			SELECT $1, $2 || '/' || n, lower(n), 1, true, 1
			FROM unnest(ARRAY['App.csproj', 'GlobalUsings.cs', 'requirements-dev.txt', 'caja.gemspec', 'Gemfile', 'otro.cs']) n`,
			projects[i].ID, slug); err != nil {
			t.Fatal(err)
		}
	}
	app := dbtest.CloudPool(t, pool)
	for family, want := range map[string][]string{
		famDotnet: {"una/App.csproj", "una/GlobalUsings.cs"},
		famPython: {"una/requirements-dev.txt"},
		famRuby:   {"una/Gemfile", "una/caja.gemspec"},
	} {
		for i, visible := range [][]string{want, nil} {
			read := &leidos{}
			if _, _, err := (Search{DB: app, JD: read}).manifestsHere(rls.WithOrg(ctx, orgs[0]), projects[i], family); err != nil {
				t.Fatal(family, err)
			}
			slices.Sort(read.rutas)
			if !slices.Equal(read.rutas, visible) {
				t.Errorf("%s, proyecto %d: leyó %v, quería %v", family, i, read.rutas, visible)
			}
		}
		none := &leidos{}
		if _, _, err := (Search{DB: app, JD: none}).manifestsHere(ctx, projects[0], family); err != nil {
			t.Fatal(family, err)
		}
		if len(none.rutas) != 0 {
			t.Errorf("%s, sin organización: leyó %v", family, none.rutas)
		}
	}
}

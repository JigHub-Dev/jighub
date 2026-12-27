package histlineas

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// countedRepo contesta el mismo diff a todo y cuenta cuántos se le piden.
type countedRepo struct {
	MoveSource
	asked atomic.Int64
}

func (r *countedRepo) DiffPath(_ context.Context, _ string, _ any, path string) (jigd.Diff, error) {
	r.asked.Add(1)
	return jigd.Diff{Files: []jigd.FileDiff{{Path: path, Op: "modify", Removed: 1, Diff: "@@ -1 +1 @@\n-func sumaDeLosImportes(lista []int) (total int) {\n+}\n"}}}, nil
}

// Al pasar el tope de un proyecto se borra lo que hace más que no se usa, y solo lo suyo.
func TestLoGuardadoDeUnProyectoTieneTope(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	repo := &countedRepo{}
	open := func(name string) saved {
		t.Helper()
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: name, Name: name, JigdProject: name, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		return saved{MoveSource: repo, db: q, project: p.ID, scope: name}
	}
	one, other := open("uno"), open("otro")
	ask := func(s saved, tx uint64) jigd.Diff {
		d, err := s.DiffPath(ctx, "p", tx, "a.go")
		if err != nil {
			t.Error(err)
		}
		return d
	}
	scan := func(dest any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	txs := func(id uuid.UUID) (out []int64) {
		t.Helper()
		scan(&out, `SELECT array_agg(tx ORDER BY tx) FROM move_diff_cache WHERE project_id = $1`, id)
		return out
	}
	usedAt := func(tx int64) (at time.Time) {
		t.Helper()
		scan(&at, `SELECT used_at FROM move_diff_cache WHERE project_id = $1 AND tx = $2`, one.project, tx)
		return at
	}

	ask(other, 10)
	ask(one, 10)
	second := ask(one, 11)
	ask(one, 12)
	var size int64
	scan(&size, `SELECT octet_length(data)::bigint FROM move_diff_cache WHERE project_id = $1 AND tx = 10`, one.project)
	// Todo viejo, lo del otro proyecto lo que más; en uno, @10 es lo más antiguo, pero se vuelve a usar ahora.
	if _, err := pool.Exec(ctx, `UPDATE move_diff_cache SET used_at = now() - interval '10 days' + tx * interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	limit := MaxSavedProject
	t.Cleanup(func() { MaxSavedProject = limit })
	MaxSavedProject = 3*size + size/2
	before := repo.asked.Load()
	ask(one, 10)
	touched := usedAt(10)
	ask(one, 10)
	if !usedAt(10).Equal(touched) {
		t.Error("el uso se apunta como mucho una vez al día, no en cada lectura")
	}
	if n := repo.asked.Load(); n != before {
		t.Errorf("leer lo guardado pidió %d diffs", n-before)
	}

	fits := func(when string) {
		t.Helper()
		var held, counted int64
		scan(&held, `SELECT coalesce(sum(octet_length(data)), 0)::bigint FROM move_diff_cache WHERE project_id = $1`, one.project)
		scan(&counted, `SELECT bytes FROM move_diff_size WHERE project_id = $1`, one.project)
		if held > MaxSavedProject || held != counted {
			t.Errorf("%s: guardados %d bytes, apuntados %d, tope %d", when, held, counted, MaxSavedProject)
		}
		if got := txs(other.project); !slices.Equal(got, []int64{10}) {
			t.Errorf("%s: el otro proyecto quedó con %v", when, got)
		}
	}
	ask(one, 13)
	fits("al pasar el tope")
	if got := txs(one.project); !slices.Equal(got, []int64{10, 12, 13}) {
		t.Errorf("se borra lo menos usado: quedan %v", got)
	}

	before = repo.asked.Load()
	if again := ask(one, 11); !reflect.DeepEqual(again, second) || repo.asked.Load() != before+1 {
		t.Errorf("lo borrado se vuelve a pedir y da lo mismo: %+v", again)
	}
	fits("al volver a pedirlo")

	MaxSavedProject = 10 * size
	var wg sync.WaitGroup
	for w := range uint64(8) {
		wg.Go(func() {
			for i := range uint64(10) {
				ask(one, 100+10*w+i)
			}
		})
	}
	wg.Wait()
	fits("con escrituras a la vez")
	ask(one, 999)
	before = repo.asked.Load()
	ask(one, 999)
	if repo.asked.Load() != before {
		t.Error("lo recién guardado no se borra")
	}
}

// statRepo cuenta las listas de archivos que se le piden.
type statRepo struct {
	MoveSource
	asked int
}

func (r *statRepo) DiffStat(context.Context, string, uint64) (jigd.Diff, error) {
	r.asked++
	return jigd.Diff{Files: []jigd.FileDiff{{Path: "nuevo.go", Op: "add", Added: 3}, {Path: "viejo.go", Op: "delete", Removed: 40}}}, nil
}

func (r *statRepo) DiffPath(context.Context, string, any, string) (jigd.Diff, error) {
	return jigd.Diff{}, nil
}

// La historia de unas líneas pide una sola vez la lista de archivos de un cambio, y no comparte la recortada de la autoría.
func TestHistoriaGuardaLaListaDeUnCambio(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "uno", Name: "uno", JigdProject: "uno", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	repo := &statRepo{}
	walk := savedWalk{Source: repo, saved: saved{MoveSource: repo, db: q, project: p.ID, scope: "uno"}}
	for range 2 {
		d, err := walk.DiffStat(ctx, "p", 7)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Files) != 1 || d.Files[0].Path != "viejo.go" || d.Files[0].Op != "delete" || d.Files[0].Removed != 40 {
			t.Fatalf("lista: %+v", d.Files)
		}
	}
	if repo.asked != 1 {
		t.Errorf("se pidió %d veces", repo.asked)
	}
}

func (r *statRepo) LogQuery(context.Context, string, jigd.LogQuery) (jigd.LogPage, error) {
	return jigd.LogPage{}, nil
}

package web_test

// Abrir un cambio ofrece «pedir revisión» a cada nombre que ha trabajado en el proyecto y que no tenga parte en él: las
// consultas a la base y las preguntas a jig no crecen con esos nombres.

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// sqlCounter es el trazador de producción y apunta además cada consulta por su nombre de sqlc (o por su principio).
type sqlCounter struct {
	pgx.QueryTracer
	pgxpool.AcquireTracer
	mu   sync.Mutex
	by   map[string]int
	idas int // viajes a la base: un lote es uno
	// viajes son las consultas de cada viaje de la última medida, en orden.
	viajes []string
}

func (c *sqlCounter) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	name, _, _ := strings.Cut(strings.TrimSpace(d.SQL), "\n")
	if rest, ok := strings.CutPrefix(name, "-- name: "); ok {
		name, _, _ = strings.Cut(rest, " ")
	} else if len(name) > 60 {
		name = name[:60]
	}
	c.mu.Lock()
	c.idas++
	if c.by != nil {
		c.by[name]++
		c.viajes = append(c.viajes, name)
	}
	c.mu.Unlock()
	return c.QueryTracer.TraceQueryStart(ctx, conn, d)
}

// Lo que va en un lote (db.Juntas) se cuenta igual.
func (c *sqlCounter) TraceBatchStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceBatchStartData) context.Context {
	for _, q := range d.Batch.QueuedQueries {
		c.TraceQueryStart(ctx, conn, pgx.TraceQueryStartData{SQL: q.SQL, Args: q.Arguments})
	}
	c.mu.Lock()
	c.idas -= len(d.Batch.QueuedQueries) - 1
	if n := len(c.viajes) - len(d.Batch.QueuedQueries); c.by != nil && n >= 0 {
		c.viajes = append(c.viajes[:n], strings.Join(c.viajes[n:], " + "))
	}
	c.mu.Unlock()
	return ctx
}
func (*sqlCounter) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}
func (*sqlCounter) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData)     {}

// during devuelve las consultas hechas mientras corre f.
func (c *sqlCounter) during(f func()) map[string]int {
	c.mu.Lock()
	c.by, c.viajes = map[string]int{}, nil
	c.mu.Unlock()
	f()
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.by
	c.by = nil
	return out
}

func total(by map[string]int) (n int) {
	for _, v := range by {
		n += v
	}
	return n
}

func countingEnv(t *testing.T) (*env, *sqlCounter) {
	t.Helper()
	ctx := context.Background()
	wide := dbtest.Pool(t)
	tracer := db.Tracer()
	c := &sqlCounter{QueryTracer: tracer, AcquireTracer: tracer.(pgxpool.AcquireTracer)}
	pc := wide.Config()
	pc.ConnConfig.Tracer = c
	counted, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(counted.Close)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, counted, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	svc, err := auth.New(wide, store.New(wide), cfg.BaseURL, false)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: store.New(wide), pl: wide}
	return e, c
}

func TestAbrirUnCambioNoConsultaPorCadaNombre(t *testing.T) {
	e, counter := countingEnv(t)
	ctx := context.Background()
	e.login(t)
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	// addNames suma nombres que han trabajado en el proyecto: con sesión y sin ella, y algunos vinculados a una cuenta.
	me, err := e.q.GetUserByHandleLower(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	added := 0
	addNames := func(n int) {
		t.Helper()
		var names, linked []string
		for i := added; i < added+n; i++ {
			name := fmt.Sprintf("carril-%04d", i)
			if i%3 == 0 {
				name += "/sub"
			}
			names = append(names, name)
			if i%10 == 1 {
				root, _, _ := strings.Cut(name, "/")
				linked = append(linked, root)
			}
		}
		added += n
		if _, err := e.pl.Exec(ctx, `INSERT INTO trunk_counts (project_id, kind, name_hash, name, changes, last_tx)
			SELECT $1, 'agent', sha256(convert_to(n, 'UTF8')), n, 1, 2 FROM unnest($2::text[]) n`, p.ID, names); err != nil {
			t.Fatal(err)
		}
		if _, err := e.q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: linked, UserID: me.ID, CreatedBy: me.ID}); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{"/equipo/jig/cambio/2", "/equipo/jig/cambio/2/archivos"}
	type cost struct {
		sql     map[string]int
		jig     int
		offered int
	}
	visit := func(path string) cost {
		t.Helper()
		lastJigd.mu.Lock()
		before := len(lastJigd.ops)
		lastJigd.mu.Unlock()
		var page string
		by := counter.during(func() {
			w := e.get(t, path)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d", path, w.Code)
			}
			page = body(w)
		})
		lastJigd.mu.Lock()
		defer lastJigd.mu.Unlock()
		return cost{by, len(lastJigd.ops) - before, strings.Count(page, `<option value="carril-`)}
	}
	addNames(20)
	for _, path := range paths {
		visit(path) // la primera llena lo que se guarda del proyecto y no depende de los nombres
	}
	// Lo entró un agente sin cuenta: es el caso que además busca el nombre entre los de antes.
	tag, err := e.pl.Exec(ctx, `UPDATE trunk_index SET agent = 'sin-cuenta', human = NULL WHERE project_id = $1 AND tx = 2`, p.ID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("cambio 2 sin indexar: %v %v", tag, err)
	}
	few := map[string]cost{}
	for _, path := range paths {
		visit(path)
		few[path] = visit(path)
	}
	addNames(600)
	for _, path := range paths {
		visit(path)
		many := visit(path)
		was := few[path]
		t.Logf("%s: 20 nombres %d consultas, %d preguntas; 620 nombres %d consultas, %d preguntas", path,
			total(was.sql), was.jig, total(many.sql), many.jig)
		if path == paths[0] && (was.offered == 0 || many.offered <= was.offered) {
			t.Fatalf("el selector no ofrece los nombres: %d y %d", was.offered, many.offered)
		}
		if total(many.sql) > total(was.sql) || many.jig > was.jig {
			for _, name := range slices.Sorted(maps.Keys(many.sql)) {
				if many.sql[name] != was.sql[name] {
					t.Errorf("%s: %s %d -> %d", path, name, was.sql[name], many.sql[name])
				}
			}
			t.Errorf("%s: crece con los nombres (%d -> %d consultas, %d -> %d preguntas)", path, total(was.sql), total(many.sql), was.jig, many.jig)
		}
	}
}

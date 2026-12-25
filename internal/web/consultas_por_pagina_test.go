package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/web"
)

// contador anota cada consulta que sale a la base, por su nombre de sqlc.
type contador struct {
	pgx.QueryTracer
	pgxpool.AcquireTracer
	mu   sync.Mutex
	seen map[string]int
}

func (c *contador) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	line, _, _ := strings.Cut(strings.TrimSpace(d.SQL), "\n")
	if name, ok := strings.CutPrefix(line, "-- name: "); ok {
		line, _, _ = strings.Cut(name, " ")
	}
	c.mu.Lock()
	if c.seen != nil {
		c.seen[line+" "+fmt.Sprint(d.Args)]++
	}
	c.mu.Unlock()
	return c.QueryTracer.TraceQueryStart(ctx, conn, d)
}

// medir devuelve cuántas consultas hizo f, cuántas repiten nombre y argumentos, y el detalle.
func (c *contador) medir(f func()) (total, repeated int, detail []string) {
	c.mu.Lock()
	c.seen = map[string]int{}
	c.mu.Unlock()
	f()
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, n := range c.seen {
		total, repeated = total+n, repeated+n-1
		name, _, _ := strings.Cut(k, " [")
		detail = append(detail, fmt.Sprintf("%2d %s", n, name))
	}
	c.seen = nil
	slices.Sort(detail)
	return total, repeated, detail
}

// Tope de consultas de cada una de las páginas más visitadas, con sesión y en la segunda visita. Si sube, o la página hace algo
// nuevo (súbelo y dilo) o volvió a preguntar lo que ya había preguntado en la misma petición.
var topeConsultas = map[string]int{
	"/": 14, "/equipo": 46, "/equipo/jig/": 44, "/equipo/jig/arbol/": 23, "/equipo/jig/historia": 27, "/equipo/jig/cambio/1": 84,
	"/equipo/jig/issues": 43, "/equipo/jig/issues/1": 122, "/equipo/tableros/1": 30, "/avisos": 6,
	"/api/v1/projects/equipo/jig": 15, "/api/v1/projects/equipo/jig/issues": 17, "MCP list_issues": 16,
}

func TestConsultasPorPagina(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Una"}, "texto": {"cuerpo"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
	}
	if w := e.cpost(t, "/equipo/tableros", url.Values{"titulo": {"Plan"}, "visibilidad": {"internal"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear tablero: %d", w.Code)
	}
	for _, v := range []url.Values{{"borrador": {"Idea"}}, {"borrador": {"Otra"}}} {
		e.cpost(t, "/equipo/tableros/1/items", v)
	}

	token := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "org.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))

	count := &contador{}
	tracer := db.Tracer()
	count.QueryTracer, count.AcquireTracer = tracer, tracer.(pgxpool.AcquireTracer)
	pc := e.pool(t).Config()
	pc.ConnConfig.Tracer = count
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	e.h = srv.Handler()
	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)

	for _, path := range []string{
		"/", "/equipo", "/equipo/jig/", "/equipo/jig/arbol/", "/equipo/jig/historia", "/equipo/jig/cambio/1",
		"/equipo/jig/issues", "/equipo/jig/issues/1", "/equipo/tableros/1", "/avisos",
	} {
		e.get(t, path)
		var code int
		total, repeated, detail := count.medir(func() { code = e.get(t, path).Code })
		t.Logf("%-24s %d: %d consultas, %d repetidas", path, code, total, repeated)
		if os.Getenv("JIGHUB_CONSULTAS") != "" {
			t.Log("\n" + strings.Join(detail, "\n"))
		}
		revisar(t, path, code, total, detail)
	}

	for _, path := range []string{"/api/v1/projects/equipo/jig", "/api/v1/projects/equipo/jig/issues"} {
		get := func() int {
			r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			return w.Code
		}
		get()
		var code int
		total, repeated, detail := count.medir(func() { code = get() })
		t.Logf("%-36s %d: %d consultas, %d repetidas", path, code, total, repeated)
		if os.Getenv("JIGHUB_CONSULTAS") != "" {
			t.Log("\n" + strings.Join(detail, "\n"))
		}
		revisar(t, path, code, total, detail)
	}

	session, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	call := func() {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_issues", Arguments: map[string]any{"project": "equipo/jig"}})
		if err != nil || res.IsError {
			t.Fatalf("list_issues: %v %+v", err, res)
		}
	}
	call()
	total, repeated, detail := count.medir(call)
	t.Logf("%-36s %d consultas, %d repetidas", "MCP list_issues", total, repeated)
	if os.Getenv("JIGHUB_CONSULTAS") != "" {
		t.Log("\n" + strings.Join(detail, "\n"))
	}
	revisar(t, "MCP list_issues", http.StatusOK, total, detail)
}

func revisar(t *testing.T, what string, code, total int, detail []string) {
	t.Helper()
	if max, ok := topeConsultas[what]; !ok || total > max || code != http.StatusOK {
		t.Errorf("%s: %d con %d consultas, y su tope es %d\n%s", what, code, total, max, strings.Join(detail, "\n"))
	}
}

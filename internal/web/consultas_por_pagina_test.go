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
	idas []string // una por viaje a la base: el nombre de lo que fue en él
}

// nombre es el de sqlc, o la primera línea de la sentencia.
func nombre(sql string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(sql), "\n")
	if name, ok := strings.CutPrefix(line, "-- name: "); ok {
		line, _, _ = strings.Cut(name, " ")
	}
	return line
}

func (c *contador) viaje(que string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen != nil {
		c.idas = append(c.idas, que)
	}
}

func (c *contador) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	c.viaje(nombre(d.SQL))
	return c.anota(ctx, conn, d)
}

func (c *contador) anota(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	line := nombre(d.SQL)
	c.mu.Lock()
	if c.seen != nil {
		c.seen[line+" "+fmt.Sprint(d.Args)]++
	}
	c.mu.Unlock()
	return c.QueryTracer.TraceQueryStart(ctx, conn, d)
}

// Lo que va en un lote (db.Juntas) se cuenta igual.
func (c *contador) TraceBatchStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceBatchStartData) context.Context {
	var juntas []string
	for _, q := range d.Batch.QueuedQueries {
		c.anota(ctx, conn, pgx.TraceQueryStartData{SQL: q.SQL, Args: q.Arguments})
		juntas = append(juntas, nombre(q.SQL))
	}
	c.viaje(strings.Join(juntas, " + "))
	return ctx
}
func (*contador) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}
func (*contador) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData)     {}

// medir devuelve cuántas consultas hizo f, cuántas repiten nombre y argumentos, y el detalle.
func (c *contador) medir(f func()) (total, repeated int, detail []string) {
	c.mu.Lock()
	c.seen, c.idas = map[string]int{}, nil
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

// Tope de consultas de cada una de las páginas más visitadas, con sesión, en la segunda visita y con una cosa de cada. Si sube, o la página hace algo
// nuevo (súbelo y dilo) o volvió a preguntar lo que ya había preguntado en la misma petición.
// "/" es Inicio: junta lo que espera por la persona y lo que salió mal, una consulta por cada origen. La página de un cambio
// lleva tres por el enlace a su pedido.
// La portada del proyecto lleva una de más: las páginas de la wiki para la fila de documentos (portada_docs.go).
// La página de una organización lleva dos para sus proyectos (los suyos y cuáles ve quien mira): así no carga la lista
// entera de la instalación.
// La historia del proyecto lleva cinco para saber si tiene más de un capítulo y abrirse por capítulos (internal/zoom); no
// crecen con el número de cambios.
// La ficha de un issue lleva una para saber si en su pedido hay algo dejado y enlazarlo.
// Las que cuentan o listan avisos llevan una para saber qué proyectos tiene en silencio quien mira (internal/callado).
var topeConsultas = map[string]int{
	"/": 52, "/equipo": 45, "/equipo/jig/": 42, "/equipo/jig/arbol/": 25, "/equipo/jig/historia": 34, "/equipo/jig/cambio/1": 71,
	"/equipo/jig/issues": 43, "/equipo/jig/issues?q=Una": 44, "/equipo/jig/issues/1": 100, "/equipo/jig/discusiones": 32,
	"/avisos": 19, "/u/ana": 37, "/buscar?q=Una": 18,
	"/api/v1/projects/equipo/jig": 12, "/api/v1/projects/equipo/jig/issues": 15, "MCP list_issues": 14,
}

// creceHoy son las consultas de más que hoy hace cada página con 39 proyectos, avisos, issues y comentarios más. Lo que no está
// no puede crecer. Quien mejore una página baja sus dos números; ninguno sube. El de "/" pasó de 9 a 10 porque con pocas filas
// pide una consulta menos (53 a 52) y con muchas, las mismas 62.
var creceHoy = map[string]int{
	"/": 10, "/equipo": 2, "/equipo/jig/": 2, "/equipo/jig/arbol/": 2, "/equipo/jig/historia": 2, "/equipo/jig/cambio/1": 2,
	"/equipo/jig/issues": 2, "/equipo/jig/issues?q=Una": 2, "/equipo/jig/issues/1": 2, "/equipo/jig/discusiones": 2,
	"/avisos": 4, "/u/ana": 1, "/buscar?q=Una": 2, "/api/v1/projects/equipo/jig/issues": 1,
	"MCP list_issues": 1,
}

func TestConsultasPorPagina(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Una"}, "texto": {"cuerpo"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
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

	// Una cosa de cada antes de medir: así lo que sube al haber muchas es por cada fila, no por estrenar una sección.
	if w := e.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"Un comentario"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d", w.Code)
	}
	crecer(t, e, 1, 1)

	paginas := []string{
		"/", "/equipo", "/equipo/jig/", "/equipo/jig/arbol/", "/equipo/jig/historia", "/equipo/jig/cambio/1",
		"/equipo/jig/issues", "/equipo/jig/issues?q=Una", "/equipo/jig/issues/1", "/equipo/jig/discusiones", "/avisos", "/u/ana", "/buscar?q=Una",
	}
	api := []string{"/api/v1/projects/equipo/jig", "/api/v1/projects/equipo/jig/issues"}
	get := func(path string) int {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	call := func() int {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_issues", Arguments: map[string]any{"project": "equipo/jig"}})
		if err != nil || res.IsError {
			t.Fatalf("list_issues: %v %+v", err, res)
		}
		return http.StatusOK
	}
	// pasada mide cada página y cada ruta en la segunda visita.
	pasada := func() map[string]medida {
		out := map[string]medida{}
		una := func(what string, visit func() int) {
			visit()
			var code int
			total, repeated, detail := count.medir(func() { code = visit() })
			t.Logf("%-36s %d: %d consultas, %d repetidas", what, code, total, repeated)
			if os.Getenv("JIGHUB_CONSULTAS") != "" {
				t.Log("\n" + strings.Join(detail, "\n"))
			}
			out[what] = medida{code, total, detail}
		}
		for _, path := range paginas {
			una(path, func() int { return e.get(t, path).Code })
		}
		for _, path := range api {
			una(path, func() int { return get(path) })
		}
		una("MCP list_issues", call)
		return out
	}
	pocas := pasada()
	for what, m := range pocas {
		revisar(t, what, m.code, m.total, m.detail)
	}
	crecer(t, e, 2, 40)
	for what, m := range pasada() {
		if extra := m.total - pocas[what].total; extra > creceHoy[what] || m.code != http.StatusOK {
			t.Errorf("%s: %d y %d consultas más al haber más filas y proyectos; se admiten %d\n%s", what, m.code, extra, creceHoy[what],
				strings.Join(m.detail, "\n"))
		}
	}

}

type medida struct {
	code, total int
	detail      []string
}

// crecer añade, del número desde al hasta, un proyecto con su issue y un aviso, un issue en jig y un comentario en su issue 1.
func crecer(t *testing.T, e *env, desde, hasta int) {
	t.Helper()
	// Los issues de jig van del 101 en adelante: el 1 ya existe.
	for _, q := range []string{
		`INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT o.id, 'crece-' || n, 'crece-' || n, 'crece-' || n,
			CASE WHEN n % 2 = 0 THEN 'public' ELSE 'private' END FROM organizations o, generate_series($1::int, $2::int) n WHERE o.slug = 'equipo'`,
		`INSERT INTO issues (project_id, number, title, author_kind, author_name) SELECT p.id, 1, 'Una de ' || p.slug, 'user', 'ana'
			FROM generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'crece-' || n`,
		`INSERT INTO issues (project_id, number, title, author_kind, author_name) SELECT p.id, 100 + n, 'Una más ' || n, 'user', 'ana'
			FROM projects p, generate_series($1::int, $2::int) n WHERE p.slug = 'jig'`,
		`INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_id, author_name, body)
			SELECT c.project_id, c.subject_kind, c.subject_key, c.role, c.author_kind, c.author_id, c.author_name, c.body
			FROM (SELECT * FROM conv_comments WHERE role = 'comment' ORDER BY created_at LIMIT 1) c, generate_series($1::int, $2::int)`,
		`INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, href) SELECT u.id, p.id, 'mention', 'inmediata',
			'issue:1', 'Aviso de ' || p.slug, '/equipo/' || p.slug || '/issues/1'
			FROM users u, generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'crece-' || n WHERE u.handle = 'ana'`,
	} {
		e.sql(t, q, desde, hasta)
	}
}

func revisar(t *testing.T, what string, code, total int, detail []string) {
	t.Helper()
	if max, ok := topeConsultas[what]; !ok || total > max || code != http.StatusOK {
		t.Errorf("%s: %d con %d consultas, y su tope es %d\n%s", what, code, total, max, strings.Join(detail, "\n"))
	}
}

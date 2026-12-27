package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// preguntas pone delante del jigd de prueba un socket que cuenta las operaciones que se le piden.
type preguntas struct {
	mu sync.Mutex
	n  map[string]int
}

func contarPreguntas(t *testing.T, real string) (string, *preguntas) {
	t.Helper()
	dir, err := os.MkdirTemp("", "jc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	p := &preguntas{n: map[string]int{}}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				in := bufio.NewReader(conn)
				line, err := in.ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct{ Op string }
				_ = json.Unmarshal(line, &req)
				p.mu.Lock()
				p.n[req.Op]++
				p.mu.Unlock()
				up, err := net.Dial("unix", real)
				if err != nil {
					return
				}
				defer up.Close()
				if _, err := up.Write(line); err != nil {
					return
				}
				go func() {
					_, _ = io.Copy(up, in)
					up.Close() // quien preguntaba cerró
				}()
				_, _ = io.Copy(conn, up)
			}()
		}
	}()
	return sock, p
}

// tomar da lo preguntado desde la vez anterior.
func (p *preguntas) tomar() map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.n
	p.n = map[string]int{}
	return out
}

type cuentaSQL struct {
	pgx.QueryTracer
	pgxpool.AcquireTracer
	n *atomic.Int64
}

func (c cuentaSQL) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return c.QueryTracer.TraceQueryStart(ctx, conn, d)
}

// Lo que va en un lote (db.Juntas) se cuenta igual.
func (c cuentaSQL) TraceBatchStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceBatchStartData) context.Context {
	for _, q := range d.Batch.QueuedQueries {
		c.TraceQueryStart(ctx, conn, pgx.TraceQueryStartData{SQL: q.SQL, Args: q.Arguments})
	}
	return ctx
}
func (cuentaSQL) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}
func (cuentaSQL) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData)     {}

func resumido(m map[string]int) string {
	total, parts := 0, []string{}
	for _, op := range slices.Sorted(maps.Keys(m)) {
		total += m[op]
		parts = append(parts, fmt.Sprintf("%s=%d", op, m[op]))
	}
	return strconv.Itoa(total) + " (" + strings.Join(parts, " ") + ")"
}

// Lo que cuelga de un @N fijo (contenidos para el resumen, el diff y los manifiestos) se pide a jig una vez, los usos de un
// nombre se leen por tandas, y nada de lo guardado sale para quien no puede leer el proyecto.
func TestLecturasDeUnCambioFijoUnaVez(t *testing.T) {
	jd := jigdtest.Start(t)
	usa := func(pkg, name string) string {
		return "package " + pkg + "\n\nfunc " + name + "(lista []int) int {\n\treturn SumaImportes(lista)\n}\n"
	}
	jd.Create("demo", map[string]string{
		"README.md":        "# demo\n",
		"go.mod":           "module demo\n\ngo 1.24\n\nrequire example.com/uno v1.0.0\n",
		"package.json":     `{"dependencies":{"dos":"1.0.0"}}`,
		"web/package.json": `{"dependencies":{"tres":"2.0.0"}}`,
		"pkg/a/suma.go":    "package a\n\nfunc SumaImportes(lista []int) (total int) {\n\tfor _, n := range lista {\n\t\ttotal += n\n\t}\n\treturn total\n}\n",
		"pkg/a/uno.go":     usa("a", "Uno"),
		"pkg/a/dos.go":     usa("a", "Dos"),
		"pkg/b/tres.go":    usa("b", "Tres"),
		"pkg/b/cuatro.go":  usa("b", "Cuatro"),
		"suelto/cinco.go":  usa("suelto", "Cinco"),
	})
	cambio := jd.Land("demo", "", "redondea las sumas", map[string]string{
		"pkg/a/uno.go":  usa("a", "Uno") + "\nfunc OtraCosa() int {\n\treturn 1\n}\n",
		"pkg/b/tres.go": "package b\n\nfunc Tres(lista []int) int {\n\ttotal := SumaImportes(lista)\n\treturn total\n}\n",
	})
	sock, p := contarPreguntas(t, jd.Socket)

	ctx := context.Background()
	wide := dbtest.Pool(t)
	var sql atomic.Int64
	pc := wide.Config()
	tracer := db.Tracer()
	pc.ConnConfig.Tracer = cuentaSQL{tracer, tracer.(pgxpool.AcquireTracer), &sql}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(sock))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(wide)
	svc, _ := auth.New(wide, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: wide}
	e.login(t)
	token := e.newToken(t, "lecturas", "project.read")

	pedir := func(what, path string) (string, map[string]int) {
		t.Helper()
		p.tomar()
		sql.Store(0)
		var w *httptest.ResponseRecorder
		if strings.HasPrefix(path, "/api/") {
			w = e.bearer(t, http.MethodGet, path, token, "")
		} else {
			w = e.get(t, path)
		}
		asked := p.tomar()
		t.Logf("%-34s jig %s · sql %d", what, resumido(asked), sql.Load())
		if w.Code != 200 {
			t.Fatalf("%s: %d %.600s", what, w.Code, body(w))
		}
		return body(w), asked
	}
	sin := func(what string, asked map[string]int, ops ...string) {
		t.Helper()
		for _, op := range ops {
			if asked[op] != 0 {
				t.Errorf("%s: %d preguntas %q, se esperaban 0", what, asked[op], op)
			}
		}
	}

	// Calienta el índice de rutas y de símbolos con un nombre que no se mide.
	pedir("calentar", "/equipo/demo/simbolos?q=OtraCosa")

	// Usos de un nombre.
	refs := "/equipo/demo/simbolos?q=SumaImportes"
	first, asked := pedir("simbolos 1a", refs)
	mustContain(t, "usos", first, "pkg/a/uno.go", "pkg/a/dos.go", "pkg/b/tres.go", "pkg/b/cuatro.go", "suelto/cinco.go", "total := SumaImportes(lista)")
	if asked["cat"] > 1 || asked["trunk_blobs"] != 1 {
		t.Errorf("usos la primera vez: %d cat y %d trunk_blobs, se esperaban como mucho 1 (la carpeta de un solo archivo) y 1", asked["cat"], asked["trunk_blobs"])
	}
	_, asked = pedir("simbolos 2a", refs)
	sin("usos la segunda vez", asked, "cat", "trunk_blobs")

	// Resumen y diff de un cambio.
	n := strconv.FormatUint(cambio, 10)
	for _, c := range []struct{ name, path string }{
		{"resumen.json", "/equipo/demo/cambio/" + n + "/resumen.json"},
		{"diff.json", "/equipo/demo/cambio/" + n + "/diff.json"},
		{"api review-summary", "/api/v1/projects/equipo/demo/changes/" + n + "/review-summary"},
		{"api diff", "/api/v1/projects/equipo/demo/changes/" + n + "/diff"},
	} {
		one, _ := pedir(c.name+" 1a", c.path)
		two, asked := pedir(c.name+" 2a", c.path)
		sin(c.name+" la segunda vez", asked, "cat", "trunk_blobs")
		if one != two {
			t.Errorf("%s: la segunda respuesta no es la primera:\n%s\n%s", c.name, one, two)
		}
		if strings.HasSuffix(c.name, "diff.json") || c.name == "api diff" {
			mustContain(t, c.name, one, "func Tres(lista []int) int")
		}
	}

	// Dependencias: cada manifiesto se lee una vez.
	deps := "/equipo/demo/dependencias"
	first, _ = pedir("dependencias 1a", deps)
	mustContain(t, "dependencias", first, "example.com/uno", "dos", "tres")
	_, asked = pedir("dependencias 2a", deps)
	sin("dependencias la segunda vez", asked, "cat")
	jd.Land("demo", "", "sube una dependencia", map[string]string{"package.json": `{"dependencies":{"dos":"1.0.0","cuatro":"3.0.0"}}`})
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	direct := jigd.New(jd.Socket)
	if _, _, err := index.Refresh(ctx, q, direct, proj); err != nil {
		t.Fatal(err)
	}
	if _, _, err := index.RefreshPaths(ctx, q, direct, proj, 80); err != nil {
		t.Fatal(err)
	}
	after, asked := pedir("dependencias tras un cambio", deps)
	mustContain(t, "dependencias tras un cambio", after, "cuatro")
	if asked["cat"] > 1 {
		t.Errorf("tras cambiar un manifiesto se leyeron %d, se esperaba 1", asked["cat"])
	}
	pedir("simbolos tras un cambio", refs)

	// Con la memoria caliente, quien no puede leer el proyecto (privado) no recibe nada.
	owner := e.cookie
	e.cookie = nil
	for _, path := range []string{refs, deps, "/equipo/demo/cambio/" + n + "/resumen.json", "/equipo/demo/cambio/" + n + "/diff.json",
		"/api/v1/projects/equipo/demo/changes/" + n + "/review-summary", "/api/v1/projects/equipo/demo/changes/" + n + "/diff"} {
		w := e.get(t, path)
		if b := body(w); w.Code == 200 || strings.Contains(b, "total := SumaImportes") || strings.Contains(b, "pkg/a/uno.go") || strings.Contains(b, "example.com/uno") {
			t.Errorf("sin sesión %s: %d %.300s", path, w.Code, body(w))
		}
	}
	e.cookie = owner
}

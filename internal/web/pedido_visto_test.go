package web_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/terminal"
	"jighub/internal/terminalid"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Dar por visto un pedido entero solo marca como visto: por ninguno de sus caminos (web, API, jh y MCP) deja un visto bueno,
// aunque quien lo pide pueda darlo.
func TestDarPorVistoUnPedidoNoApruebaNada(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("demo", map[string]string{"a.txt": "a\n"})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	expect(t, e.cpost(t, "/equipo/demo/issues", url.Values{"titulo": {"Pedido"}, "body": {"texto"}}), http.StatusSeeOther)
	first := strconv.FormatUint(jd.Land("demo", "", "fixes #1", map[string]string{"b.txt": "b\n"}), 10)
	second := jd.Land("demo", "", "fixes #1", map[string]string{"c.txt": "c\n"})

	ana := mustUser(t, e, "ana")
	token, _, err := tokens.New(pool, authz.New(q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"}, tokens.CreateInput{
		Owner: ana, Name: "personal", TTL: 24 * time.Hour, Permissions: []authz.Action{authz.UserRead, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}
	const base = "/api/v1/projects/equipo/demo"
	// Leer los pedidos automáticos pone al día el índice del tronco; los enlaces con el issue los pone aquí la prueba.
	if code, obj := e.api(t, base+"/auto-requests", token); code != http.StatusOK {
		t.Fatalf("los pedidos automáticos: %d %v", code, obj)
	}
	firstTx, _ := strconv.ParseUint(first, 10, 64)
	for _, tx := range []uint64{firstTx, second} {
		if _, err := pool.Exec(ctx, `INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel)
			SELECT id, id, 1, $1, 'fixes' FROM projects WHERE slug = 'demo' ON CONFLICT DO NOTHING`, int64(tx)); err != nil {
			t.Fatal(err)
		}
	}
	count := func(table string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// onlySeen comprueba que el camino marcó los dos cambios y no aprobó nada, y lo deja como antes para el siguiente.
	onlySeen := func(way string) {
		t.Helper()
		if seen, approved := count("change_seen"), count("land_reviews"); seen != 2 || approved != 0 {
			t.Errorf("%s: %d vistos (se esperaban 2) y %d vistos buenos (ninguno)", way, seen, approved)
		}
		for _, table := range []string{"change_seen", "land_reviews"} {
			if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
				t.Fatal(err)
			}
		}
	}

	for _, page := range []string{"/equipo/demo/pedido/1", "/equipo/demo/pedido-auto/" + first} {
		expect(t, e.cpost(t, page+"/visto", nil), http.StatusSeeOther)
		onlySeen("web " + page)
	}

	for _, path := range []string{base + "/requests/1/seen", base + "/auto-requests/" + first + "/seen"} {
		r := httptest.NewRequest(http.MethodPost, origin+path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("API %s: %d %s", path, w.Code, w.Body)
		}
		onlySeen("API " + path)
	}

	dir := filepath.Join(t.TempDir(), "cfg")
	jh := func(stdin string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if got := terminal.Ejecutar(ctx, terminal.Entorno{Args: args, Entrada: strings.NewReader(stdin), Salida: &out, Errores: io.Writer(&out),
			Var: func(k string) string {
				if k == strings.ToUpper(terminalid.Nombre)+"_CONFIG" {
					return dir
				}
				return ""
			},
			Maquina: "portátil de ana", Sistema: "darwin arm64", Transporte: aCasa{e.h}}); got != 0 {
			t.Fatalf("jh %v: %d %s", args, got, out.String())
		}
	}
	jh(token+"\n", "entrar", origin, "--con-token")
	for _, which := range []string{"1", "@" + first} {
		jh("", "pedido", "visto", "equipo/demo", which)
		onlySeen("jh pedido visto " + which)
	}

	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	n, _ := strconv.Atoi(first)
	for _, args := range []map[string]any{{"project": "equipo/demo", "number": 1}, {"project": "equipo/demo", "change": n}} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "mark_request_seen", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("MCP %v: %v %+v", args, err, res)
		}
		onlySeen("MCP mark_request_seen")
	}
}

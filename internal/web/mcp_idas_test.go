package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Las llamadas de MCP que más hace un agente van pocas veces a la base, y muchas a la vez contestan. El tope cuenta idas, no
// consultas: un lote es una. La nube va más veces: cada llamada de dentro fija su organización.
func TestMCPDeAgenteLeeJunto(t *testing.T) {
	for _, modo := range []config.Mode{config.ModeSingle, config.ModeCloud} {
		t.Run(string(modo), func(t *testing.T) { mcpDeAgente(t, modo) })
	}
}

func mcpDeAgente(t *testing.T, modo config.Mode) {
	ctx := t.Context()
	e := nuevoEntornoAgentes(t)
	const p = "equipo/jig"
	persona := e.conectar(e.ana, e.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	for _, titulo := range []string{"Uno", "Dos", "Tres", "Cuatro"} {
		if out, bad := herramienta(t, persona, "open_issue", map[string]any{"project": p, "title": titulo, "body": "cuerpo"}); bad {
			t.Fatal(out)
		}
	}
	for n := 1; n <= 4; n++ {
		if out, bad := herramienta(t, persona, "queue_update", map[string]any{"project": p, "number": n, "action": "add"}); bad {
			t.Fatal(out)
		}
	}
	if out, bad := herramienta(t, persona, "comment", map[string]any{"project": p, "issue": 1, "body": "Un comentario"}); bad {
		t.Fatal(out)
	}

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
	arranque := ctx
	if modo == config.ModeCloud {
		pool = dbtest.CloudPool(t, pool)
		arranque = rls.Maintenance(ctx, "prueba: arranque")
	}
	srv, err := web.New(arranque, config.Config{Mode: modo, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo",
		OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(arranque)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	raw, _, err := tokens.New(e.pl, authz.New(e.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(e.ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: e.bot, Name: "idas", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(raw)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	for _, c := range []struct {
		tool        string
		args        map[string]any
		says        string
		most, cloud int
	}{
		{"my_status", nil, "Lo de", 48, 50},
		{"get_project", map[string]any{"project": p}, "tu rol", 50, 68},
		{"take_issue", map[string]any{"project": p}, "Tomaste el issue", 110, 122},
		{"get_issue", map[string]any{"project": p, "number": 1}, "Un comentario", 57, 68},
		{"list_issues", map[string]any{"project": p}, "Cuatro", 15, 20},
	} {
		var trips []string
		var queries int
		for range 3 { // las primeras escriben lo que solo pasa una vez (último uso de la ficha)
			var out string
			var bad bool
			queries, _, _ = count.medir(func() {
				out, bad = herramienta(t, session, c.tool, c.args)
				trips = count.hechas()
			})
			if bad || !strings.Contains(out, c.says) {
				t.Fatalf("%s: %s", c.tool, out)
			}
		}
		t.Logf("%s: %d consultas, %d idas", c.tool, queries, len(trips))
		most := c.most
		if modo == config.ModeCloud {
			most = c.cloud
		}
		if len(trips) > most {
			t.Errorf("%s: %d idas a la base, y su tope es %d:\n%s", c.tool, len(trips), most, strings.Join(trips, "\n"))
		}
	}

	all, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	var wait sync.WaitGroup
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"my_status", nil}, {"get_project", map[string]any{"project": p}}, {"take_issue", map[string]any{"project": p}},
		{"get_issue", map[string]any{"project": p, "number": 1}}, {"list_issues", map[string]any{"project": p}},
	} {
		for range 4 {
			wait.Go(func() {
				res, err := session.CallTool(all, &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
				if err != nil || (res.IsError && c.tool != "take_issue") { // tomar de más se niega: tiene tope
					var said string
					if res != nil && len(res.Content) > 0 {
						said = res.Content[0].(*mcp.TextContent).Text
					}
					t.Errorf("%s a la vez que las demás: %v %s", c.tool, err, said)
				}
			})
		}
	}
	wait.Wait()
}

// hechas son las idas apuntadas desde que empezó la medida en curso.
func (c *contador) hechas() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.idas...)
}

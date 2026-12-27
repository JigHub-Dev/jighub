package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Muchos agentes toman de la cola a la vez, de varias cuentas y organizaciones, con el servidor de verdad y dos o tres
// conexiones: todas las llamadas contestan, ninguna se queda sin conexión y cada issue lo tiene uno solo. Y quien pierde el
// acceso entre dos take_issue no toma el segundo: lo recordado no pasa de una llamada.
func TestTomarIssueMuchosALaVez(t *testing.T) {
	e := nuevoEntornoAgentes(t)
	ctx := context.Background()
	jig := mustOrg(t, e.env)
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	app, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: otra.ID, Slug: "app", Name: "app", JigdProject: "otra-app", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	carla := e.addUser(t, "carla", "", false)
	add := func(org store.Organization, p store.Project, u store.User, role string) {
		t.Helper()
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
	}
	add(otra, app, carla, "owner")
	add(jig, e.proyecto, e.beto, "contributor")

	type agente struct {
		project, raw string
		id           uuid.UUID
	}
	var agents []agente
	tk := tokens.New(e.pl, authz.New(e.q))
	for _, g := range []struct {
		who     store.User
		org     store.Organization
		p       store.Project
		project string
		n       int
	}{{e.ana, jig, e.proyecto, "equipo/jig", 6}, {e.beto, jig, e.proyecto, "equipo/jig", 6}, {carla, otra, app, "otra/app", 4}} {
		for i := range g.n {
			bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: fmt.Sprintf("%s-%d", g.who.Handle, i), DisplayName: "Agente", ResponsibleUserID: &g.who.ID})
			if err != nil {
				t.Fatal(err)
			}
			add(g.org, g.p, bot, "contributor")
			raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(g.who), IP: "203.0.113.1"}, tokens.CreateInput{Owner: bot, Name: "toma",
				Permissions: []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead}})
			if err != nil {
				t.Fatal(err)
			}
			agents = append(agents, agente{g.project, raw, bot.ID})
		}
	}
	for _, g := range []struct {
		who     store.User
		project string
		n       int
	}{{e.ana, "equipo/jig", 24}, {carla, "otra/app", 8}} {
		s := e.conectar(g.who, g.who, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
		for n := 1; n <= g.n; n++ {
			if out, bad := herramienta(t, s, "open_issue", map[string]any{"project": g.project, "title": fmt.Sprintf("Trabajo %d", n), "body": "cuerpo"}); bad {
				t.Fatal(out)
			}
			if out, bad := herramienta(t, s, "queue_update", map[string]any{"project": g.project, "number": n, "action": "add"}); bad {
				t.Fatal(out)
			}
		}
	}

	for _, mode := range []config.Mode{config.ModeSingle, config.ModeCloud} {
		for _, conns := range []int32{2, 3} {
			t.Run(fmt.Sprintf("%s-%d", mode, conns), func(t *testing.T) {
				pc := e.pool(t).Config()
				pc.MaxConns, pc.MinConns = conns, 0
				pc.ConnConfig.Tracer = db.Tracer() // el de producción: esperar una conexión tiene plazo
				pool, err := pgxpool.NewWithConfig(ctx, pc)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(pool.Close)
				boot := ctx
				if mode == config.ModeCloud {
					pool = dbtest.CloudPoolSize(t, pool, conns)
					boot = rls.Maintenance(ctx, "prueba: arranque")
				}
				srv, err := web.New(boot, config.Config{Mode: mode, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo",
					OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}, pool, fakeJigd(t, t.TempDir()))
				if err != nil {
					t.Fatal(err)
				}
				srv.Bootstrap(boot)
				ts := httptest.NewServer(srv.Handler())
				t.Cleanup(ts.Close)
				sessions := make([]*mcp.ClientSession, len(agents))
				for i, a := range agents {
					s, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
						&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(a.raw)}, DisableStandaloneSSE: true}, nil)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = s.Close() })
					sessions[i] = s
				}

				// take lanza las llamadas a la vez y dice cuántas tomaron algo; las demás tienen que haber contestado.
				take := func(what string, callers []int, project func(i int) string) int {
					t.Helper()
					all, stop := context.WithTimeout(ctx, 30*time.Second)
					defer stop()
					var mu sync.Mutex
					var wait sync.WaitGroup
					took := 0
					refused := map[string]int{}
					for _, i := range callers {
						wait.Go(func() {
							args := map[string]any{}
							if p := project(i); p != "" {
								args["project"] = p
							}
							res, err := sessions[i].CallTool(all, &mcp.CallToolParams{Name: "take_issue", Arguments: args})
							mu.Lock()
							defer mu.Unlock()
							if err != nil {
								t.Errorf("%s: sin respuesta: %v", what, err)
								return
							}
							said := res.Content[0].(*mcp.TextContent).Text
							if strings.HasPrefix(said, "Tomaste") {
								took++
								return
							}
							refused[fmt.Sprintf("%v %.90s", res.IsError, said)]++
						})
					}
					wait.Wait()
					if n := pool.Stat().CanceledAcquireCount(); n > 0 {
						t.Fatalf("%s: %d esperas de conexión vencidas", what, n)
					}
					for said, n := range refused {
						if strings.HasPrefix(said, "true") && !strings.Contains(said, "no se pueden tomar más") {
							t.Errorf("%s: %d veces: %s", what, n, said)
						}
					}
					var held int
					if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM issue_queue WHERE holder <> ''`).Scan(&held); err != nil {
						t.Fatal(err)
					}
					if held != took {
						t.Errorf("%s: %d llamadas dicen que tomaron y hay %d issues tomados; %v", what, took, held, refused)
					}
					return took
				}
				free := func() {
					e.sql(t, `UPDATE issue_queue SET holder = '', holder_user = NULL, holder_owner = NULL, holder_assigned = false, taken_at = NULL, expires_at = NULL, changed = false`)
					e.sql(t, `DELETE FROM issue_assignees`)
				}
				everyone := make([]int, len(agents))
				for i := range everyone {
					everyone[i] = i
				}
				own := func(i int) string { return agents[i].project }
				mixed := func(i int) string { // uno de cada dos pide sin proyecto: entre todos los suyos
					if i%2 == 1 {
						return ""
					}
					return agents[i].project
				}
				for round := range 3 {
					free()
					if got := take(fmt.Sprintf("distintos, ronda %d", round), everyone, mixed); got != len(agents) {
						t.Errorf("distintos: tomaron %d de %d", got, len(agents))
					}
					free()
					e.sql(t, `UPDATE issue_queue q SET changed = true FROM issues i WHERE i.id = q.issue_id AND i.number <> 1`)
					if got := take(fmt.Sprintf("el mismo, ronda %d", round), everyone, mixed); got != 2 {
						t.Errorf("el mismo: tomaron %d, y hay un issue libre en cada uno de los dos proyectos", got)
					}
					free()
					same := []int{0, 0, 0, 0, 0, 0, 0, 0, 6, 6, 6, 6, 12, 12, 12, 12}
					if got := take(fmt.Sprintf("un agente varias veces, ronda %d", round), same, own); got != 9 {
						t.Errorf("un agente varias veces: tomaron %d, y el tope es 3 por cada uno de los tres", got)
					}
				}
				free()

				for i, c := range []struct {
					what    string
					project bool
					remove  []string
				}{
					{"sin ser miembro", true, []string{`DELETE FROM project_roles WHERE user_id = $1`, `DELETE FROM org_members WHERE user_id = $1`}},
					{"sin ser miembro, sin decir proyecto", false, []string{`DELETE FROM project_roles WHERE user_id = $1`, `DELETE FROM org_members WHERE user_id = $1`}},
					// Pasar a lector no vale como caso: tomar pide comentar, y un lector comenta.
					{"con el token sin permiso de comentar", true, []string{`UPDATE api_tokens SET permissions = array_remove(permissions, 'project.comment') WHERE user_id = $1`}},
					{"con el token revocado", true, []string{`UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1`}},
				} {
					// Cada vuelta del montaje gasta agentes: uno distinto por caso, y al final se les devuelve lo suyo.
					a, s := agents[i], sessions[i]
					args := map[string]any{}
					if c.project {
						args["project"] = a.project
					}
					free()
					call := func() (string, bool) {
						res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "take_issue", Arguments: args})
						if err != nil {
							return err.Error(), false
						}
						said := res.Content[0].(*mcp.TextContent).Text
						return said, !res.IsError && strings.HasPrefix(said, "Tomaste")
					}
					for range 2 {
						if said, took := call(); !took {
							t.Fatalf("%s: con acceso tenía que tomar: %s", c.what, said)
						}
					}
					for _, q := range c.remove {
						if _, err := e.pl.Exec(ctx, q, a.id); err != nil {
							t.Fatal(err)
						}
					}
					said, took := call()
					t.Logf("%s: %.160s", c.what, said)
					var held int
					if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM issue_queue WHERE holder <> ''`).Scan(&held); err != nil {
						t.Fatal(err)
					}
					if took || held > 2 {
						t.Errorf("%s: tomó otro (%d tomados): %s", c.what, held, said)
					}
					if _, err := e.pl.Exec(ctx, `UPDATE api_tokens SET revoked_at = NULL, permissions = '{project.read,project.comment,project.land,user.read}' WHERE user_id = $1`, a.id); err != nil {
						t.Fatal(err)
					}
					if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: jig.ID, UserID: a.id, Role: "contributor"}); err != nil {
						t.Fatal(err)
					}
					if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: jig.ID, ProjectID: e.proyecto.ID, UserID: &a.id, Role: "contributor"}); err != nil {
						t.Fatal(err)
					}
				}
				free()
			})
		}
	}
}

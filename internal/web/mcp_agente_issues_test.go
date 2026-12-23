package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// entornoAgentes es equipo/jig con un agente de ana (contribuye en él) y otro de beto, que no tiene nada allí. conectar abre
// /mcp con un token de esos permisos para esa cuenta.
type entornoAgentes struct {
	*env
	ana, beto, bot, ajeno store.User
	proyecto              store.Project
	conectar              func(dueno, responsable store.User, perms ...authz.Action) *mcp.ClientSession
}

func nuevoEntornoAgentes(t *testing.T) *entornoAgentes {
	t.Helper()
	e := &entornoAgentes{env: newEnv(t)}
	e.login(t)
	ctx := context.Background()
	e.ana = mustUser(t, e.env, "ana")
	org := mustOrg(t, e.env)
	var err error
	if e.beto, err = e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"}); err != nil {
		t.Fatal(err)
	}
	if e.bot, err = e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ayudante", DisplayName: "Ayudante", ResponsibleUserID: &e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if e.ajeno, err = e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "forastero", DisplayName: "Forastero", ResponsibleUserID: &e.beto.ID}); err != nil {
		t.Fatal(err)
	}
	if e.proyecto, err = e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: e.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: e.proyecto.ID, UserID: &e.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	tk := tokens.New(e.pl, authz.New(e.q))
	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	e.conectar = func(dueno, responsable store.User, perms ...authz.Action) *mcp.ClientSession {
		t.Helper()
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(responsable), IP: "203.0.113.1"}, tokens.CreateInput{Owner: dueno, Name: "mcp", Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		s, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
			&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(raw)}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	return e
}

func herramienta(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	t.Logf("%s:\n%s", name, b.String())
	return b.String(), res.IsError
}

func TestMCPAgenteCambiaIssues(t *testing.T) {
	e := nuevoEntornoAgentes(t)
	persona := e.conectar(e.ana, e.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	triaje := e.conectar(e.bot, e.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	comenta := e.conectar(e.bot, e.ana, authz.ProjectRead, authz.ProjectComment)
	ajeno := e.conectar(e.ajeno, e.beto, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)

	const p = "equipo/jig"
	for _, titulo := range []string{"Uno", "Dos", "Tres"} {
		if out, bad := herramienta(t, persona, "open_issue", map[string]any{"project": p, "title": titulo}); bad {
			t.Fatal(out)
		}
	}
	for quien, s := range map[string]*mcp.ClientSession{"sin project.land": comenta, "de otro dueño": ajeno} {
		if out, bad := herramienta(t, s, "update_issue", map[string]any{"project": p, "number": 1, "state": "closed"}); !bad {
			t.Fatalf("%s: cerró el issue de otra persona: %s", quien, out)
		}
	}

	// Bloquear la conversación es moderar: update_issue no lo admite.
	res, err := triaje.CallTool(context.Background(), &mcp.CallToolParams{Name: "update_issue", Arguments: map[string]any{"project": p, "number": 1, "locked": true}})
	if err == nil && !res.IsError {
		t.Fatal("update_issue bloqueó una conversación")
	}

	ficha, _ := herramienta(t, triaje, "get_issue", map[string]any{"project": p, "number": 1})
	marca := regexp.MustCompile(`text_version: (\S+)`).FindStringSubmatch(ficha)
	if marca == nil {
		t.Fatalf("get_issue no da la marca: %s", ficha)
	}
	if out, bad := herramienta(t, triaje, "update_issue", map[string]any{"project": p, "number": 1, "title": "Sin marca"}); !bad {
		t.Fatalf("editó sin text_version: %s", out)
	}
	for _, c := range []struct {
		args map[string]any
		dice string
	}{
		{map[string]any{"title": "Uno corregido", "text_version": marca[1], "add_assignees": []string{"ana"}}, "Uno corregido"},
		{map[string]any{"pinned": true, "add_blocked_by": []int{2}, "parent": 3}, "Lo bloquea #2"},
		{map[string]any{"remove_blocked_by": []int{2}, "parent": 0, "remove_assignees": []string{"ana"}}, "asignado: nadie"},
		{map[string]any{"state": "closed", "state_reason": "duplicate", "duplicate_of": 2}, "Duplicado de #2."},
		{map[string]any{"state": "open"}, "· abierto"},
	} {
		c.args["project"], c.args["number"] = p, 1
		out, bad := herramienta(t, triaje, "update_issue", c.args)
		if bad || !strings.Contains(out, c.dice) {
			t.Fatalf("%v: falta %q en %s", c.args, c.dice, out)
		}
	}
}

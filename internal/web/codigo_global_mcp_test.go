package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// search_code por /mcp solo mira y solo cuenta lo que alcanza el TOKEN del agente: ni lo que además ve quien responde por él
// (ana, dueña de equipo), ni lo privado de una organización ajena.
func TestMCPBuscarCodigoEnTodosLosProyectos(t *testing.T) {
	e := globalEnv(t) // equipo/jig y equipo/otro (de ana) y zzajena/zzoculto, ajeno
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	equipo := mustOrg(t, e)
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	var jig uuid.UUID
	for _, slug := range []string{"jig", "otro"} {
		p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: equipo.ID, Slug: slug})
		if err != nil {
			t.Fatal(err)
		}
		if slug == "jig" {
			jig = p.ID
		}
		if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: equipo.ID, ProjectID: p.ID, UserID: &bot.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
	}
	tk := tokens.New(e.pl, authz.New(e.q))
	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	connect := func(owner store.User, projects ...uuid.UUID) *mcp.ClientSession {
		t.Helper()
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
			tokens.CreateInput{Owner: owner, Name: "mcp", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: projects})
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
	seal := regexp.MustCompile(`[0-9a-f]{16}`)
	search := func(s *mcp.ClientSession, query string) string {
		t.Helper()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "search_code", Arguments: map[string]any{"query": query}})
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		if res.IsError {
			t.Fatalf("%s: %s", query, b.String())
		}
		return seal.ReplaceAllString(b.String(), "SELLO")
	}

	bounded := connect(bot, jig)
	out := search(bounded, "hola")
	mustContain(t, "token de un proyecto", out, "equipo/jig @2", "en 1 proyecto(s)", "Se buscó en 1 proyecto(s)")
	notContain(t, "token de un proyecto", out, "equipo/otro", "zzoculto", "zzajena", "after=")
	// Pedirlo por su nombre responde igual que pedir uno que no existe.
	if a, b := search(bounded, "hola proyecto:equipo/otro"), search(bounded, "hola proyecto:equipo/noexiste"); a != b || !strings.Contains(a, "No hay proyectos") {
		t.Errorf("fuera del token se distingue de lo que no existe:\n%s\n---\n%s", a, b)
	}

	// Sin acotar, el agente ve los dos suyos; lo ajeno, nunca.
	out = search(connect(bot), "hola")
	mustContain(t, "agente sin acotar", out, "equipo/jig @2", "equipo/otro @2", "Se buscó en 2 proyecto(s)")
	notContain(t, "agente sin acotar", out, "zzoculto", "zzajena")

	person := connect(ana)
	out = search(person, "hola")
	notContain(t, "privado ajeno", out, "zzoculto", "zzajena")
	if a, b := search(person, "hola org:zzajena"), search(person, "hola org:noexiste"); a != b {
		t.Errorf("la organización ajena se distingue de una que no existe:\n%s\n---\n%s", a, b)
	}
}

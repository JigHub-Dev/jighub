package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/mcpsrv"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

type conToken string

func (c conToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(c))
	return http.DefaultTransport.RoundTrip(r)
}

// mcpReal sirve /mcp sobre la API de la prueba y devuelve una llamada con ese token: el texto y si fue un error.
func (f *fixture) mcpReal(t *testing.T, token string) func(string, map[string]any) (string, bool) {
	t.Helper()
	srv := httptest.NewServer(mcpsrv.New(mcpsrv.Deps{
		Authenticate: f.tok.AuthenticateMCP,
		API:          f.h,
		Internal:     api.Internal,
		Charge:       f.a.Charge,
		Allow:        func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
	}))
	t.Cleanup(srv.Close)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: conToken(token)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return func(tool string, args map[string]any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), res.IsError
	}
}

// Poner al día y aplicar sugerencias por MCP y por `jh`: sin el permiso o de otro dueño, no.
func TestMCPyJhSugerenciasSinPermiso(t *testing.T) {
	a := newAutoAPI(t)
	bot, _ := a.agenteDe(t, a.diego, "claude-diego", authz.ProjectRead, authz.ProjectPropose)
	corto := a.token(t, bot, a.diego, authz.ProjectRead, authz.UserRead)
	_, ajeno := a.agenteDe(t, a.lectora(t), "codex-rita", authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand, authz.UserRead)
	uno := []map[string]any{{"id": "00000000-0000-0000-0000-000000000001", "rev": 1}}
	base := a.servidor(t)
	for quien, token := range map[string]string{"sin permiso": corto, "de otro dueño": ajeno} {
		call := a.mcpReal(t, token)
		for tool, args := range map[string]map[string]any{
			"rebase_proposal":   {"project": "acme/abierto", "proposal": 1, "version": 1},
			"apply_suggestions": {"project": "acme/abierto", "proposal": 1, "version": 1, "suggestions": uno},
		} {
			if out, failed := call(tool, args); !failed {
				t.Errorf("%s, %s: no lo rechazó: %s", quien, tool, out)
			}
		}
		jh := jhDe(t, base, token)
		for _, orden := range [][]string{
			{"propuesta", "al-dia", "acme/abierto", "1", "--de", "1"},
			{"propuesta", "aplicar", "acme/abierto", "1", "--de", "1", "--cuales", "00000000-0000-0000-0000-000000000001:1"},
			{"cambio", "aplicar", "acme/abierto", "1", "--cuales", "00000000-0000-0000-0000-000000000001:1"},
		} {
			if code, out := jh(orden...); code == 0 {
				t.Errorf("%s, jh %v: no lo rechazó: %s", quien, orden, out)
			}
		}
	}
	if pr := a.pr(a.pub); pr.Rev != 1 {
		t.Fatalf("la propuesta cambió: versión %d", pr.Rev)
	}
}

// agenteDe crea un agente de esa persona con un token de esos permisos.
func (f *fixture) agenteDe(t *testing.T, owner store.User, handle string, perms ...authz.Action) (store.User, string) {
	t.Helper()
	bot, err := f.acc.CreateAgent(context.Background(), f.caller(owner), accounts.AgentInput{Handle: handle})
	if err != nil {
		t.Fatal(err)
	}
	return bot, f.token(t, bot, owner, perms...)
}

// Un agente cierra, reabre, marca, pide revisión y deja pedida la unión por MCP con lo que puede quien responde por él; sin el
// permiso, o siendo de otro dueño que no puede unir, recibe un no.
func TestMCPAccionesDePropuesta(t *testing.T) {
	a := newAutoAPI(t)
	bot, tok := a.agenteDe(t, a.diego, "claude-diego", authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand)
	a.role(a.pub, bot, "maintainer")
	corto := a.token(t, bot, a.diego, authz.ProjectRead)
	rita := a.lectora(t)
	_, ajeno := a.agenteDe(t, rita, "codex-rita", authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand)

	on := func(extra map[string]any) map[string]any {
		m := map[string]any{"project": "acme/abierto", "proposal": 1}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	llamadas := []struct {
		tool string
		args map[string]any
	}{
		{"merge_proposal", on(map[string]any{"version": 1})},
		{"merge_proposal", on(map[string]any{"version": 1, "when_green": true})},
		{"set_proposal_state", on(map[string]any{"action": "close"})},
		{"set_proposal_state", on(map[string]any{"action": "draft"})},
		{"set_proposal_labels", on(map[string]any{"add": []string{"bug"}})},
		{"set_proposal_reviewers", on(map[string]any{"add": []string{"diego"}})},
	}
	for quien, token := range map[string]string{"sin permiso": corto, "de otro dueño": ajeno} {
		call := a.mcpReal(t, token)
		for _, c := range llamadas {
			if out, failed := call(c.tool, c.args); !failed {
				t.Errorf("%s, %s %v: no lo rechazó: %s", quien, c.tool, c.args, out)
			}
		}
	}
	if a.asked() {
		t.Fatal("quedó pedida la unión")
	}

	call := a.mcpReal(t, tok)
	for _, c := range []struct {
		tool, wants string
		args        map[string]any
	}{
		{"set_proposal_state", "borrador", on(map[string]any{"action": "draft"})},
		{"set_proposal_state", "lista para revisión", on(map[string]any{"action": "ready"})},
		{"set_proposal_state", "cerrada", on(map[string]any{"action": "close"})},
		{"set_proposal_state", "reabierta", on(map[string]any{"action": "reopen"})},
		{"set_proposal_reviewers", "@diego: pendiente", on(map[string]any{"add": []string{"diego"}})},
		{"set_proposal_reviewers", "nadie", on(map[string]any{"remove": []string{"diego"}})},
		{"merge_proposal", "se unirá sola", on(map[string]any{"version": 1, "when_green": true})},
		{"set_proposal_state", "ya no se unirá sola", on(map[string]any{"action": "cancel_auto_merge"})},
	} {
		if out, failed := call(c.tool, c.args); failed || !strings.Contains(out, c.wants) {
			t.Fatalf("%s %v: %v %s", c.tool, c.args, failed, out)
		}
	}
}

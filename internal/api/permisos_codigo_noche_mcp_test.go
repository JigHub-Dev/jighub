package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/api"
	"jighub/internal/mcpsrv"
	"jighub/internal/tokens"
)

var mcpRequestID = regexp.MustCompile(`req_[0-9a-f]+`)

// Las herramientas de Código de /mcp, en tabla: con un proyecto que no se puede leer contestan lo mismo que con uno que no
// existe y sin preguntarle nada a jig; las que escriben no dejan a un token de solo lectura.
func TestPermisosDeCodigoPorMCPEnTabla(t *testing.T) {
	n := nadaQueVer(t)
	n.conTodasLasRutas(t)
	srv := httptest.NewServer(mcpsrv.New(mcpsrv.Deps{
		Authenticate: n.tok.AuthenticateMCP,
		API:          n.h,
		Internal:     api.Internal,
		Charge:       n.a.Charge,
		Origin:       "https://hub.example.com",
		Allow:        func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
	}))
	t.Cleanup(srv.Close)
	connect := func(token string) func(string, map[string]any) (string, bool) {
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
			return mcpRequestID.ReplaceAllString(b.String(), "req"), res.IsError
		}
	}

	type a = map[string]any
	// En los argumentos, «P» es el proyecto que no se puede leer.
	reads := []struct {
		tool string
		args a
	}{
		{"compare_projects", a{"project": "P"}},
		{"compare_projects", a{"project": "P", "with": "acme/abierto", "path": "secreto.go"}},
		{"compare_projects", a{"project": "acme/abierto", "with": "P"}},
		{"compare_projects", a{"project": "acme/abierto", "with": "P", "summary": true}},
		{"change_impact", a{"project": "P", "change": 2}},
		{"change_impact", a{"project": "P", "proposal": 1}},
		{"external_definition", a{"project": "P", "path": "secreto.go", "name": "Secreto"}},
		{"symbol_uses", a{"project": "P", "name": "Secreto"}},
		{"find_files", a{"project": "P", "query": "secreto"}},
		{"project_languages", a{"project": "P"}},
		{"related_files", a{"project": "P", "paths": []string{"secreto.go"}}},
		{"related_tests", a{"project": "P", "paths": []string{"secreto.go"}}},
		{"task_context", a{"project": "P", "task": "Secreto"}},
		{"path_owners", a{"project": "P", "path": "secreto.go"}},
		{"path_authors", a{"project": "P", "path": "secreto.go"}},
		{"check_codeowners", a{"project": "P"}},
		{"check_config", a{"project": "P"}},
		{"check_doc_links", a{"project": "P"}},
		{"project_card", a{"project": "P"}},
		{"line_mentions", a{"project": "P", "path": "secreto.go"}},
		{"line_history", a{"project": "P", "path": "secreto.go", "lines": "1-2"}},
		{"text_history", a{"project": "P", "text": "Secreto"}},
		{"code_todos", a{"project": "P"}},
		{"code_size", a{"project": "P"}},
		{"deleted_files", a{"project": "P"}},
		{"hot_files", a{"project": "P"}},
		{"list_files", a{"project": "P", "changes": true}},
		{"list_changes", a{"project": "P"}},
		{"find_symbol", a{"project": "P", "name": "Secreto"}},
		{"search_symbols", a{"project": "P", "query": "Secreto"}},
		{"file_outline", a{"project": "P", "path": "secreto.go"}},
		{"get_review", a{"project": "P", "change": 2, "summary": true}},
		{"get_review", a{"project": "P", "proposal": 1, "summary": true}},
		{"compare_changes", a{"project": "P", "from": 1, "to": 2, "summary": true}},
		{"dependencies", a{"project": "P", "change": 2}},
		{"dependencies", a{"project": "P", "dependents": true}},
		{"analysis_results", a{"project": "P"}},
		{"published_badges", a{"project": "P"}},
		{"read_link", a{"url": "https://hub.example.com/P"}},
		{"read_link", a{"url": "https://hub.example.com/P/cambio/2"}},
	}
	writes := []struct {
		tool     string
		args     a
		proposes bool // en un proyecto público basta con poder proponer
	}{
		{"move_files", a{"project": "P", "path": "secreto.go", "to": "otro.go"}, true},
		{"restore_file", a{"project": "P", "path": "secreto.go", "tx": 1}, true},
		{"write_files", a{"project": "P", "motive": "x", "files": []a{{"path": "secreto.go", "edits": []a{{"old": "a", "new": "b"}}}}}, true},
		{"mark_format_only", a{"project": "P", "change": 2}, true},
		{"follow_analysis", a{"project": "P", "follow": true}, false},
		{"set_analysis_threshold", a{"project": "P", "kind": "coverage", "min": 80}, false},
		{"retire_badge", a{"project": "P", "badge": "cobertura"}, false},
		{"triage_analysis_finding", a{"project": "P", "finding": "00000000-0000-0000-0000-000000000001", "action": "dismiss", "reason": "r"}, false},
	}
	on := func(args a, project string) a {
		out := a{}
		for k, v := range args {
			if s, ok := v.(string); ok {
				switch {
				case s == "P":
					v = project
				case k == "url":
					v = strings.Replace(s, "/P", "/"+project, 1)
				}
			}
			out[k] = v
		}
		return out
	}
	// hidden: lo que dice del cerrado es lo que diría de uno que no existe.
	hidden := func(who string, call func(string, a) (string, bool), tool string, args a) {
		t.Helper()
		got, failed := call(tool, on(args, "acme/cerrado"))
		ghost, ghostFailed := call(tool, on(args, "acme/noexiste"))
		if !failed || !ghostFailed || got != strings.ReplaceAll(ghost, "acme/noexiste", "acme/cerrado") {
			t.Errorf("%s, %s %v: %v %q / de uno que no existe: %v %q", who, tool, args, failed, got, ghostFailed, ghost)
		}
	}
	// /mcp no entra sin token: el anónimo (el primero) no está aquí.
	for _, who := range n.blind[1:] {
		call := connect(who.token)
		for _, r := range reads {
			hidden(who.who, call, r.tool, r.args)
		}
		for _, w := range writes {
			hidden(who.who, call, w.tool, w.args)
		}
		for _, q := range []struct{ tool, query string }{
			{"search_code", "Secreto proyecto:P"},
			{"search_code", "Secreto proyecto:P tronco:otro"},
			{"search_changes", "ruta:secreto.go proyecto:P"},
		} {
			got, failed := call(q.tool, a{"query": strings.Replace(q.query, "P", "acme/cerrado", 1)})
			ghost, ghostFailed := call(q.tool, a{"query": strings.Replace(q.query, "P", "acme/noexiste", 1)})
			if failed != ghostFailed || got != strings.ReplaceAll(ghost, "acme/noexiste", "acme/cerrado") {
				t.Errorf("%s, %s %q: se distingue de lo que no existe: %q / %q", who.who, q.tool, q.query, got, ghost)
			}
		}
	}
	readOnly, outside := connect(n.readOnly), connect(n.outside)
	for _, w := range writes {
		for _, project := range []string{"acme/cerrado", "acme/abierto"} {
			if out, failed := readOnly(w.tool, on(w.args, project)); !failed {
				t.Errorf("solo lectura, %s en %s: no lo rechazó: %s", w.tool, project, out)
			}
		}
		if !w.proposes {
			if out, failed := outside(w.tool, on(w.args, "acme/abierto")); !failed {
				t.Errorf("de otra organización, %s en el público: no lo rechazó: %s", w.tool, out)
			}
		}
	}
	if got := n.asked.Load(); got != 0 {
		t.Errorf("jig recibió %d peticiones de quien no podía", got)
	}
}

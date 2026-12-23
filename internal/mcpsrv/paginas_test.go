package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// Lo que se corta se sigue desde la propia herramienta: el cursor llega a la API escapado y el siguiente sale en la respuesta.
func TestLasListasCortadasSeSiguenConCursor(t *testing.T) {
	ctx := context.Background()
	const cursor, escapado = "a b&c=d", "cursor=a+b%26c%3Dd"
	var seen []string
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.RequestURI())
		body := `{"data":[{}],"next_cursor":"sig","thread":[{"id":"c"}],"thread_next_cursor":"sig"}`
		if strings.HasSuffix(r.URL.Path, "/packages/npm/x") {
			body = `{"name":"x","versions":[` + strings.TrimSuffix(strings.Repeat(`{"version":"1"},`, 31), ",") + `]}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	})
	srv := mcp.NewServer(&mcp.Implementation{Name: "jighub", Version: "test"}, nil)
	register(srv, &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx})
	ct, st := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(tool string, args map[string]any) (string, bool) {
		t.Helper()
		seen = nil
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		var b strings.Builder
		for _, part := range res.Content {
			if tc, ok := part.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), res.IsError
	}
	project := func(more ...any) map[string]any {
		args := map[string]any{"project": "a/b", "cursor": cursor}
		for i := 0; i+1 < len(more); i += 2 {
			args[more[i].(string)] = more[i+1]
		}
		return args
	}
	sigue := `(hay más: repite con cursor="sig")`
	for _, c := range []struct {
		tool string
		args map[string]any
		path string // principio de la primera petición
		want string
	}{
		{"list_packages", project(), "/api/v1/projects/a/b/packages?", sigue},
		{"incidents", project(), "/api/v1/projects/a/b/incidents?", sigue},
		{"flaky_tests", project(), "/api/v1/projects/a/b/verification/flaky-tests?", sigue},
		{"list_environments", project(), "/api/v1/projects/a/b/environments?", sigue},
		{"wiki_search", project(), "/api/v1/projects/a/b/wiki/pages?", sigue},
		{"wiki_search", project("deleted", true), "/api/v1/projects/a/b/wiki/deleted?", sigue},
		{"wiki_read", project("page", "x"), "/api/v1/projects/a/b/wiki/pages/x/history?", sigue},
		{"wiki_images", project(), "/api/v1/projects/a/b/wiki/images?", sigue},
		{"wiki_changes", project(), "/api/v1/projects/a/b/wiki/changes?", sigue},
		{"list_freezes", project(), "/api/v1/projects/a/b/freezes?", sigue},
		{"rule_history", project(), "/api/v1/projects/a/b/rules/history?", sigue},
		{"freeze_pass_request", project(), "/api/v1/projects/a/b/freezes/pass-requests?", sigue},
		{"held_change", project(), "/api/v1/projects/a/b/approvals?", sigue},
		{"automation_log", project(), "/api/v1/projects/a/b/", sigue},
		{"project_exports", project(), "/api/v1/projects/a/b/exports?", sigue},
		{"list_boards", map[string]any{"org": "a", "cursor": cursor}, "/api/v1/orgs/a/boards?", sigue},
		{"org_page", map[string]any{"org": "a", "cursor": cursor}, "/api/v1/orgs/a/projects?", sigue},
		{"list_collections", map[string]any{"cursor": cursor}, "/api/v1/collections?", sigue},
		{"list_starred", map[string]any{"cursor": cursor}, "/api/v1/user/stars?", sigue},
		{"list_topics", map[string]any{"cursor": cursor}, "/api/v1/topics?", sigue},
		{"explore_agents", map[string]any{"cursor": cursor}, "/api/v1/explore/agents?", sigue},
		{"find_starter_issues", map[string]any{"cursor": cursor}, "/api/v1/starters?", sigue},
		{"explore_projects", map[string]any{"cursor": cursor}, "/api/v1/explore?", sigue},
		{"my_work", map[string]any{"cursor": cursor}, "/api/v1/projects?", sigue},
		{"get_issue", project("number", 1), "/api/v1/projects/a/b/issues/1?limit=20&", sigue},
		{"get_discussion", project("number", 1), "/api/v1/projects/a/b/discussions/1?limit=20&", sigue},
		{"get_review", project("proposal", 2), "/api/v1/projects/a/b/proposals/2/comments?limit=30&", sigue},
		{"get_review", project("change", 3, "thread_id", "h"), "/api/v1/projects/a/b/changes/3/comments?limit=30&thread_id=h&", sigue},
		{"get_review", map[string]any{"project": "a/b", "change": 3, "reviews_cursor": cursor}, "/api/v1/projects/a/b/changes/3/reviews?limit=100&", `(hay más: repite con reviews_cursor="sig")`},
		{"triage_queue", project("queue", "del-autor"), "/api/v1/projects/a/b/issues?", `(hay más: repite con queue="del-autor" cursor="sig")`},
	} {
		out, failed := call(c.tool, c.args)
		if failed || !strings.Contains(out, c.want) {
			t.Errorf("%s: falta %q en:\n%s", c.tool, c.want, out)
		}
		if len(seen) == 0 || !strings.HasPrefix(seen[0], c.path) || !strings.Contains(seen[0], escapado) {
			t.Errorf("%s: pidió %v", c.tool, seen)
		}
	}

	// my_work junta varias listas: de cada una dice con qué seguir.
	out, _ := call("my_work", map[string]any{})
	for _, w := range []string{"search_issues", "review_queue", `list_notifications cursor="sig"`, sigue} {
		if !strings.Contains(out, w) {
			t.Errorf("my_work: falta %q en:\n%s", w, out)
		}
	}
	// El árbol de versiones de un paquete llega entero de la API: se sigue por posición.
	version := map[string]any{"project": "a/b", "format": "npm", "name": "x"}
	if out, _ := call("get_package", version); !strings.Contains(out, "(1 versiones más: repite con offset=30)") {
		t.Errorf("get_package:\n%s", out)
	}
	version["offset"] = 30
	if out, _ := call("get_package", version); strings.Contains(out, "versiones más") || strings.Count(out, "- 1 @0") != 1 {
		t.Errorf("get_package con offset:\n%s", out)
	}
	// Sin saber de qué cola es, el cursor no se manda.
	if _, failed := call("triage_queue", project()); !failed || len(seen) != 0 {
		t.Errorf("triage_queue sin queue: %v", seen)
	}
}

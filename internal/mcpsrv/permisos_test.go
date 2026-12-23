package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// Cada herramienta de /mcp, con las rutas de la API que usa para escribir. /mcp no tiene permisos propios: pide lo que pida
// la ruta (api/permisos_test.go). Una herramienta nueva no pasa hasta que aparezca aquí, y una de solo lectura no escribe.
var herramientas = map[string]struct {
	args    []map[string]any
	escribe []string
}{
	"my_work":        {args: []map[string]any{{}}},
	"create_project": {[]map[string]any{{"org": "a", "name": "b"}}, []string{"POST /api/v1/orgs/a/projects/empty"}},
	"take_issue":     {[]map[string]any{{"project": "a/b", "agent": "claude-1"}}, []string{"POST /api/v1/projects/a/b/queue/next"}},
	"queue_update": {[]map[string]any{{"project": "a/b", "number": 1, "action": "renew", "agent": "claude-1"}, {"project": "a/b", "number": 1, "action": "release", "agent": "claude-1", "reason": "r"}},
		[]string{"POST /api/v1/projects/a/b/issues/1/queue/renew", "POST /api/v1/projects/a/b/issues/1/queue/release"}},
	"ask_question": {[]map[string]any{{"project": "a/b", "agent": "claude-1", "question": "q"}}, []string{"POST /api/v1/projects/a/b/questions"}},
	"get_answer":   {args: []map[string]any{{"project": "a/b", "id": "00000000-0000-0000-0000-000000000001"}}},
	"withdraw_question": {[]map[string]any{{"project": "a/b", "id": "00000000-0000-0000-0000-000000000001", "agent": "claude-1"}},
		[]string{"DELETE /api/v1/projects/a/b/questions/00000000-0000-0000-0000-000000000001"}},
	"dependencies": {args: []map[string]any{{"project": "a/b"}, {"project": "a/b", "list": true}, {"project": "a/b", "sbom": "spdx"}}},
	"triage_dependency_alert": {[]map[string]any{{"project": "a/b", "alert": "x", "action": "dismiss", "reason": "r"}, {"project": "a/b", "alert": "x", "action": "reopen"}},
		[]string{"POST /api/v1/projects/a/b/dependencies/alerts/x/dismiss", "POST /api/v1/projects/a/b/dependencies/alerts/x/reopen"}},
	"analysis_results": {args: []map[string]any{{"project": "a/b"}, {"project": "a/b", "coverage": true, "path": "a.go"}}},
	"triage_analysis_finding": {[]map[string]any{{"project": "a/b", "finding": "x", "action": "dismiss", "reason": "r"}, {"project": "a/b", "finding": "x", "action": "reopen"}},
		[]string{"POST /api/v1/projects/a/b/analysis/findings/x/dismiss", "POST /api/v1/projects/a/b/analysis/findings/x/reopen"}},
	"graft_change": {[]map[string]any{{"project": "a/b", "change": 3}, {"project": "a/b", "change": 3, "trunk": "v1", "motive": "m"}},
		[]string{"POST /api/v1/projects/a/b/changes/3/graft"}},
	"issue_templates": {args: []map[string]any{{"project": "a/b"}}},
	"get_issue":       {args: []map[string]any{{"project": "a/b", "number": 1}}},
	"can_land":        {args: []map[string]any{{"project": "a/b"}}},
	"trunk_status":    {args: []map[string]any{{"project": "a/b"}, {"project": "a/b", "change": 3}}},
	"find_symbol":     {args: []map[string]any{{"project": "a/b", "name": "Run"}, {"project": "a/b", "name": "no es", "change": 3}}},
	"symbol_uses":     {args: []map[string]any{{"project": "a/b", "name": "Run"}, {"project": "a/b", "name": "Run", "path": "x.go", "line": 3, "after": "a/c"}}},
	"file_outline":    {args: []map[string]any{{"project": "a/b", "path": "x.go"}}},
	"line_history":    {args: []map[string]any{{"project": "a/b", "path": "x.go", "lines": "1-3", "change": 3}}},
	"path_authors":    {args: []map[string]any{{"project": "a/b", "path": "src"}}},
	"text_history":    {args: []map[string]any{{"project": "a/b", "text": "algo", "change": 3}}},
	"list_changes":    {args: []map[string]any{{"project": "a/b"}, {"project": "a/b", "path": "x.go", "agent": "a", "person": "p", "since": "3d", "until": "2026-12-31", "after": "c"}}},
	"search_changes":  {args: []map[string]any{{"query": "x"}, {"query": "x", "after": "a/b"}}},
	"search_issues":   {args: []map[string]any{{"query": "x"}, {"query": "x", "cursor": "abc"}}},
	"search_code":     {args: []map[string]any{{"query": "x"}, {"query": "x", "regex": true, "case": true, "word": true, "after": "a/b"}}},
	"get_review":      {args: []map[string]any{{"project": "a/b", "change": 3}, {"project": "a/b", "proposal": 2, "path": "x"}}},
	"list_packages":   {args: []map[string]any{{"project": "a/b"}}},
	"get_package":     {args: []map[string]any{{"project": "a/b", "format": "npm", "name": "x"}}},
	"get_snippet":     {args: []map[string]any{{"snippet": "abcdefghijklmnopqrstuv"}}},
	"save_snippet": {[]map[string]any{{"files": []map[string]any{{"name": "a.md", "content": "x"}}}, {"files": []map[string]any{{"name": "a.md", "content": "x"}}, "snippet": "abcdefghijklmnopqrstuv"}},
		[]string{"POST /api/v1/fragments", "PATCH /api/v1/fragments/abcdefghijklmnopqrstuv"}},
	"open_issue": {[]map[string]any{{"project": "a/b", "title": "t"}}, []string{"POST /api/v1/projects/a/b/issues"}},
	"upload_issue_image": {[]map[string]any{{"project": "a/b", "content_base64": "aGk="}},
		[]string{"POST /api/v1/projects/a/b/issue-images"}},
	"get_issue_image": {args: []map[string]any{{"project": "a/b", "id": "00000000-0000-0000-0000-000000000001"}}},
	"comment": {[]map[string]any{{"project": "a/b", "body": "x", "issue": 1}, {"project": "a/b", "body": "x", "proposal": 2}, {"project": "a/b", "body": "x", "change": 3}, {"project": "a/b", "body": "x", "discussion": 4}},
		[]string{"POST /api/v1/projects/a/b/issues/1/comments", "POST /api/v1/projects/a/b/proposals/2/comments", "POST /api/v1/projects/a/b/changes/3/comments", "POST /api/v1/projects/a/b/discussions/4/comments"}},
	"answer_review": {[]map[string]any{{"project": "a/b", "change": 3, "verdict": "ok"}, {"project": "a/b", "change": 3, "verdict": "resolve", "body": "x", "review_id": "r"}},
		[]string{"POST /api/v1/projects/a/b/changes/3/reviews", "POST /api/v1/projects/a/b/reviews/r/resolve"}},
	"revert_changes": {[]map[string]any{{"project": "a/b", "changes": "3"}, {"project": "a/b", "changes": "3", "confirm": true, "reason": "r", "seen": "x"}},
		[]string{"POST /api/v1/projects/a/b/reverts", "POST /api/v1/projects/a/b/reverts"}},
	"propose_change": {[]map[string]any{{"project": "a/b", "title": "t", "base_tx": 1, "patch": "p"}, {"project": "a/b", "title": "t", "base_tx": 1, "patch": "p", "proposal": 2, "version": 1}, {"project": "a/b", "title": "t", "proposal": 2}},
		[]string{"POST /api/v1/projects/a/b/proposals", "POST /api/v1/projects/a/b/proposals/2/versions", "PATCH /api/v1/projects/a/b/proposals/2"}},
	"release_watch":       {args: []map[string]any{{"project": "a/b"}}},
	"find_starter_issues": {args: []map[string]any{{}, {"language": "Go", "for_people": true}}},
	"explore_projects":    {args: []map[string]any{{}, {"query": "x", "topic": "y"}, {"similar_to": "a/b"}, {"collection": "x"}}},
	"list_collections":    {args: []map[string]any{{}}},
	"mark_notification": {[]map[string]any{{"id": "7"}},
		[]string{"PUT /api/v1/user/notifications/7"}},
	"set_discussion": {[]map[string]any{{"project": "a/b", "number": 1, "state": "cerrada"}},
		[]string{"PATCH /api/v1/projects/a/b/discussions/1"}},
	"contributing":     {args: []map[string]any{{"project": "a/b"}}},
	"list_discussions": {args: []map[string]any{{"project": "a/b"}}},
	"get_discussion":   {args: []map[string]any{{"project": "a/b", "number": 1}}},
	"open_discussion": {[]map[string]any{{"project": "a/b", "category": "general", "title": "t", "body": "x"}},
		[]string{"POST /api/v1/projects/a/b/discussions"}},
	"get_release": {args: []map[string]any{{"project": "a/b"}, {"project": "a/b", "tag": "v1"}}},
	"react_release": {[]map[string]any{{"project": "a/b", "tag": "v1", "emoji": "+1"}, {"project": "a/b", "tag": "v1", "emoji": "+1", "remove": true}},
		[]string{"POST /api/v1/projects/a/b/releases/v1/reactions", "DELETE /api/v1/projects/a/b/releases/v1/reactions"}},
	"open_release_discussion": {[]map[string]any{{"project": "a/b", "tag": "v1"}},
		[]string{"POST /api/v1/projects/a/b/releases/v1/discussion"}},
	"set_release_watch": {[]map[string]any{{"project": "a/b", "releases": true}},
		[]string{"PUT /api/v1/projects/a/b/release-watch"}},
	"wiki_search": {args: []map[string]any{{"project": "a/b"}, {"project": "a/b", "query": "clave"}}},
	"wiki_read":   {args: []map[string]any{{"project": "a/b", "page": "inicio"}, {"project": "a/b", "page": "inicio", "history": true}}},
	"wiki_write": {[]map[string]any{{"project": "a/b", "title": "t", "body": "x"}, {"project": "a/b", "page": "inicio", "page_id": "00000000-0000-0000-0000-000000000001", "base_rev": 1, "body": "x"}},
		[]string{"POST /api/v1/projects/a/b/wiki/pages", "PATCH /api/v1/projects/a/b/wiki/pages/inicio"}},
}

func TestCadaHerramientaDeclaraLoQueEscribe(t *testing.T) {
	ctx := context.Background()
	var wrote []string
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			wrote = append(wrote, r.Method+" "+r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	})
	srv := mcp.NewServer(&mcp.Implementation{Name: "jighub", Version: "test"}, nil)
	register(srv, &session{d: Deps{IssueImages: true, API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx})
	ct, st := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != len(herramientas) {
		t.Errorf("hay %d herramientas y la tabla tiene %d", len(list.Tools), len(herramientas))
	}
	for _, tool := range list.Tools {
		h, known := herramientas[tool.Name]
		if !known {
			t.Errorf("%s no está en la tabla", tool.Name)
			continue
		}
		if tool.Annotations.ReadOnlyHint != (len(h.escribe) == 0) {
			t.Errorf("%s: ReadOnlyHint=%v y la tabla dice que escribe en %v", tool.Name, tool.Annotations.ReadOnlyHint, h.escribe)
		}
		wrote = nil
		for _, args := range h.args {
			// La API falsa contesta vacío: lo que importa es lo que la herramienta intenta escribir, no lo que responde.
			if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: args}); err != nil {
				t.Errorf("%s: %v", tool.Name, err)
			}
		}
		if !slices.Equal(wrote, h.escribe) {
			t.Errorf("%s escribe en %v; la tabla dice %v", tool.Name, wrote, h.escribe)
		}
	}
}

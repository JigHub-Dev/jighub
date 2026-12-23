package mcpsrv

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

func TestIdempotencyKeyVaEnLaCabeceraYDiceSiEsRepetida(t *testing.T) {
	var claves []string
	seen := map[string]bool{}
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clave := r.Header.Get("Idempotency-Key")
		claves = append(claves, clave)
		if clave != "" && seen[clave] {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		seen[clave] = true
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"number":4,"url":"u"}`)
	})
	ctx := context.Background()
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
	abrir := func(args map[string]any) string {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "open_issue", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%v %v", err, res)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	args := map[string]any{"project": "a/b", "title": "t", "idempotency_key": "k-1"}
	if out := abrir(args); strings.Contains(out, "Repetida") {
		t.Errorf("la primera: %q", out)
	}
	if out := abrir(args); !strings.Contains(out, "Repetida") || !strings.Contains(out, "a/b#4") {
		t.Errorf("la repetida: %q", out)
	}
	abrir(map[string]any{"project": "a/b", "title": "t"})
	if strings.Join(claves, ",") != "k-1,k-1," {
		t.Errorf("claves: %q", claves)
	}
}

func TestLasHerramientasQueCreanAdmitenIdempotencyKey(t *testing.T) {
	quieren := map[string]bool{"add_board_item": true, "answer_review": true, "ask_question": true, "comment": true, "open_discussion": true,
		"open_issue": true, "post_board_update": true, "propose_change": true, "record_deployment": true, "review_proposal": true,
		"save_snippet": true, "write_files": true,
		"apply_suggestions": true, "backport_proposal": true, "comment_cell": true, "comment_snippet": true, "copy_snippet": true, "create_automation": true,
		"create_board": true, "create_freeze": true, "create_organization": true, "create_plan": true, "create_project": true, "create_project_from_template": true,
		"create_recurring_issue": true, "create_release": true, "create_webhook": true, "derive_project": true, "export_project": true,
		"graft_change": true, "import_issues": true, "issue_filters": true, "launch_recurring_issue": true, "manage_collection": true, "manage_invite_links": true,
		"manage_marker": true, "manage_profile_list": true, "manage_property": true, "manage_team": true, "manage_trunk": true,
		"migrate_project": true, "open_release_discussion": true, "request_review": true, "restore_file": true, "revert_changes": true,
		"rollback_environment": true, "run_task": true, "save_label": true, "save_milestone": true, "save_org_milestone": true,
		"save_reply_template": true, "save_search": true, "set_autolink": true, "set_discussion": true, "set_proposal_state": true,
		"split_proposal": true, "update_incident": true, "wiki_suggest": true, "wiki_write": true}
	vistas := 0
	for _, tool := range allTools(t) {
		esquema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		tiene := strings.Contains(string(esquema), `"idempotency_key"`)
		if tiene != quieren[tool.Name] {
			t.Errorf("%s: idempotency_key %v", tool.Name, tiene)
		}
		if tiene {
			vistas++
		}
	}
	if vistas != len(quieren) {
		t.Errorf("se vieron %d de %d", vistas, len(quieren))
	}
}

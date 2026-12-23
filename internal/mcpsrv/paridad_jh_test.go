package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

// Herramientas que igualan órdenes de jh: lo que usan de la API, para la tabla de permisos_test.go.
func init() {
	read := func(name string, args ...map[string]any) {
		e := herramientas["list_boards"]
		e.args = args
		herramientas[name] = e
	}
	write := func(name string, writes []string, args ...map[string]any) {
		e := herramientas["react_release"]
		e.args, e.escribe = args, writes
		herramientas[name] = e
	}
	const id = "00000000-0000-0000-0000-000000000001"
	read("list_organizations", map[string]any{}, map[string]any{"cursor": "c"})
	read("org_rule_violations", map[string]any{"org": "a"})
	read("get_change_patch", map[string]any{"project": "a/b", "change": 3}, map[string]any{"project": "a/b", "change": 3, "from": 1, "path": "src", "trunk": "v2"})
	read("queue_limits", map[string]any{"project": "a/b"})
	read("list_issue_views", map[string]any{})
	read("list_security_reports", map[string]any{"project": "a/b"})
	read("get_security_report", map[string]any{"project": "a/b", "id": id})
	read("project_traffic", map[string]any{"project": "a/b"})
	write("task_to_sub_issue", []string{"POST /api/v1/projects/a/b/issues/1/tasks/2/sub-issue"},
		map[string]any{"project": "a/b", "number": 1, "task": 2, "text_version": "v"})
	write("save_issue_view", []string{"POST /api/v1/user/issue-views", "PATCH /api/v1/user/issue-views/" + id},
		map[string]any{"name": "n", "query": "is:open"}, map[string]any{"id": id, "name": "m"})
	write("delete_issue_view", []string{"DELETE /api/v1/user/issue-views/" + id}, map[string]any{"id": id})
	write("set_package_tag", []string{"PUT /api/v1/projects/a/b/packages/npm/x/tags/beta", "DELETE /api/v1/projects/a/b/packages/npm/x/tags/beta"},
		map[string]any{"project": "a/b", "format": "npm", "name": "x", "tag": "beta", "version": "1.0.0"},
		map[string]any{"project": "a/b", "format": "npm", "name": "x", "tag": "beta", "remove": true})
	write("cancel_issue_import", []string{"DELETE /api/v1/projects/a/b/issue-source-imports/" + id, "DELETE /api/v1/projects/a/b/issue-imports/" + id},
		map[string]any{"project": "a/b", "id": id}, map[string]any{"project": "a/b", "id": id, "archive": true})
	write("reply_security_report", []string{"POST /api/v1/projects/a/b/security-reports/" + id + "/messages"},
		map[string]any{"project": "a/b", "id": id, "body": "x"})
}

func TestGetChangePatchPideYSigue(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, "diff --git a/x b/x\n+uno\n", &seen)
	got, err := s.getChangePatch(ctx, changePatchInput{Project: "a/b", Change: 5, From: 2, Path: "src"})
	if err != nil || seen != "GET /api/v1/projects/a/b/compare/patch?from=2&path=src&to=5" {
		t.Fatalf("%v %q", err, seen)
	}
	if !strings.Contains(got, "\n+uno\n") {
		t.Errorf("el parche no va tal cual: %q", got)
	}
	ctx, s = codeSession(http.StatusOK, strings.Repeat("+linea\n", 6000), &seen)
	got, err = s.getChangePatch(ctx, changePatchInput{Project: "a/b", Change: 5})
	if err != nil || seen != "GET /api/v1/projects/a/b/changes/5/patch" || !strings.Contains(got, "offset=29995.") {
		t.Errorf("%v %q", err, seen)
	}
}

func TestTaskToSubIssueDiceElNuevo(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusCreated, `{"number":12,"url":"https://x/a/b/issues/12"}`, &seen)
	got, err := s.taskToSubIssue(ctx, taskToSubIssueInput{Project: "a/b", Number: 3, Task: 1, TextVersion: "v1"})
	if err != nil || seen != `POST /api/v1/projects/a/b/issues/3/tasks/1/sub-issue {"text_version":"v1"}` || !strings.Contains(got, "#12 de #3") {
		t.Errorf("%v %q %q", err, seen, got)
	}
}

package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// En qué tableros está un issue: con sus valores, y solo los tableros que quien pide puede leer.
func TestTablerosDeUnIssue(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	f.a.SetIssues(api.IssueTools{Issues: iss, Conv: c, Labels: l})
	f.a.SetBoards(api.BoardTools{Boards: boards.New(f.pool, f.q, iss, l), Access: boards.Access{Authz: authz.New(f.q)}})
	f.maintains(t, f.ana, f.pub)
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	all := []authz.Action{authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead, authz.ProjectComment, authz.UserRead}
	person := f.token(t, f.ana, f.ana, all...)
	outside := f.token(t, f.ana, f.ana, authz.ProjectRead) // sin org.read no lee un tablero interno

	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", person, `{"title":"Red"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	const url = "/api/v1/projects/acme/abierto/issues/1/boards"
	code, obj, _, _ := f.get(url, person)
	if code != 200 || len(obj["data"].([]any)) != 0 {
		t.Fatalf("sin tableros: %d %v", code, obj)
	}
	base := f.servidor(t)
	jh := jhDe(t, base, person)
	run := func(args ...string) string {
		t.Helper()
		code, out := jh(args...)
		if code != 0 {
			t.Fatalf("jh %s: %d %s", strings.Join(args, " "), code, out)
		}
		return out
	}
	run("tablero", "crear", "acme", "--titulo", "Plan")
	run("tablero", "item", "nuevo", "acme", "1", "--issue", "abierto#1")
	_, obj, _, _ = f.get(url, person)
	data := obj["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("un tablero: %v", obj)
	}
	item := data[0].(map[string]any)["item_id"].(string)
	run("tablero", "item", "valor", "acme", "1", item, "Estado", "En curso")
	run("tablero", "item", "valor", "acme", "1", "abierto#1", "Estado", "En curso") // el issue vale como nombre del ítem
	if out := run("issue", "tableros", "acme/abierto", "1"); !strings.Contains(out, "Plan") || !strings.Contains(out, "Estado: En curso") {
		t.Fatalf("jh: %s", out)
	}
	if _, obj, _, _ = f.get(url, outside); len(obj["data"].([]any)) != 0 {
		t.Fatalf("un tablero interno sin org.read: %v", obj)
	}
	run("tablero", "item", "archivar", "acme", "1", item)
	if _, obj, _, _ = f.get(url, person); len(obj["data"].([]any)) != 1 {
		t.Fatalf("quien cambia el tablero ve el archivado: %v", obj)
	}
	if _, obj, _, _ = f.get(url, f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead)); len(obj["data"].([]any)) != 0 {
		t.Fatalf("sin poder cambiar el tablero no asoma el archivado: %v", obj)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/abierto/issues/9/boards", person); code != 404 {
		t.Fatalf("issue que no existe: %d", code)
	}
}

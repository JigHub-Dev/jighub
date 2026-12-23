package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAPILoEnviado(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.withIssues()
	f.withCommunity()
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := f.acc.CreateAgent(ctx, f.caller(carla), accounts.AgentInput{Handle: "claude-carla"})
	if err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead)
	out := f.token(t, carla, carla, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	agent := f.token(t, bot, carla, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	const base = "/api/v1/projects/acme/abierto"
	want := func(code int, method, path, token, body string) map[string]any {
		t.Helper()
		got, obj, _ := f.send(method, path, token, body)
		if got != code {
			t.Fatalf("%s %s: %d %v", method, path, got, obj)
		}
		return obj
	}
	items := func(token, query string) []any {
		t.Helper()
		list, _ := want(http.StatusOK, "GET", "/api/v1/user/contributions"+query, token, "")["items"].([]any)
		return list
	}
	want(http.StatusUnauthorized, "GET", "/api/v1/user/contributions", "", "")
	want(http.StatusBadRequest, "GET", "/api/v1/user/contributions?turn=nadie", out, "")

	want(http.StatusCreated, "POST", base+"/issues", agent, `{"title":"Falta una tilde"}`)
	got := items(out, "")
	if len(got) != 1 {
		t.Fatalf("la persona ve lo de su agente: %v", got)
	}
	if it := got[0].(map[string]any); it["kind"] != "issue" || it["by"] != "claude-carla" || it["turn"] != "theirs" {
		t.Errorf("sin respuesta, toca esperar: %v", it)
	}
	// Contesta quien mantiene: le toca a quien lo mandó.
	want(http.StatusCreated, "POST", base+"/issues/1/comments", maint, `{"body":"¿En qué página?"}`)
	if got := items(agent, "?turn=yours"); len(got) != 1 {
		t.Fatalf("toca contestar: %v", got)
	}
	want(http.StatusCreated, "POST", base+"/issues/1/comments", out, `{"body":"En la portada."}`)
	if got := items(out, "?turn=yours"); len(got) != 0 {
		t.Errorf("ya contestó: %v", got)
	}
	// Lo de un proyecto donde es miembro no es «a otros».
	want(http.StatusCreated, "POST", base+"/issues", maint, `{"title":"Propia"}`)
	if got := items(maint, ""); len(got) != 0 {
		t.Errorf("lo del proyecto propio no sale: %v", got)
	}
}

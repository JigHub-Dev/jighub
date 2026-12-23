package api_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestCambiarEquiposPorLaAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.h = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	ajeno, err := f.acc.CreateAgent(ctx, f.caller(carla), accounts.AgentInput{Handle: "claude-carla"})
	if err != nil {
		t.Fatal(err)
	}

	mine := f.token(t, f.ana, f.ana, authz.OrgTeams)
	if code, o, _ := f.send("POST", "/api/v1/orgs/acme/teams", mine, `{"slug":"revisores"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	outside := f.token(t, ajeno, carla, authz.OrgRead)
	for _, r := range [][3]string{
		{"POST", "/api/v1/orgs/acme/teams", `{"slug":"colado"}`},
		{"PUT", "/api/v1/orgs/acme/teams/revisores/members/beto", ``},
		{"DELETE", "/api/v1/orgs/acme/teams/revisores", ``},
	} {
		if code, o, _ := f.send(r[0], r[1], outside, r[2]); code != 404 {
			t.Errorf("de fuera, %s %s: %d %v", r[0], r[1], code, o)
		}
		if code, o, _ := f.send(r[0], r[1], f.token(t, f.ana, f.ana, authz.OrgRead), r[2]); code != 403 {
			t.Errorf("sin marcar, %s %s: %d %v", r[0], r[1], code, o)
		}
	}
	for _, method := range []string{"PUT", "DELETE"} {
		if code, o, _ := f.send(method, "/api/v1/orgs/acme/teams/revisores/members/beto", mine, ""); code != 204 {
			t.Errorf("%s miembro: %d %v", method, code, o)
		}
	}
	// Un agente no suma: lo pide (202), sigue sin estar, y ni él ni nadie por él lo acepta.
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	bot := f.token(t, f.bot, f.ana, authz.OrgTeams)
	const member = "/api/v1/orgs/acme/teams/revisores/members/beto"
	if code, o, _ := f.send("PUT", member, bot, ""); code != 202 || o["status"] != "pending" {
		t.Fatalf("un agente pide: %d %v", code, o)
	}
	list := f.teamAsks("/api/v1/orgs/acme/teams/revisores/join-requests", mine)
	if len(list) != 1 {
		t.Fatalf("pendiente: %v", list)
	}
	if r, _ := list[0].(map[string]any); r["account"] != "beto" || r["requested_by"] != "claude-ana" {
		t.Errorf("con quién la pidió: %v", r)
	}
	if code, o, _ := f.send("POST", "/api/v1/orgs/acme/teams/revisores/join-requests/beto", bot, `{"accept":true}`); code != 403 {
		t.Errorf("un agente acepta: %d %v", code, o)
	}
	team, err := f.q.GetTeamBySlug(ctx, store.GetTeamBySlugParams{OrgID: f.org.ID, Slug: "revisores"})
	if err != nil {
		t.Fatal(err)
	}
	if in, err := f.q.IsTeamMember(ctx, store.IsTeamMemberParams{TeamID: team.ID, UserID: f.beto.ID}); err != nil || in {
		t.Fatalf("pedido no es sumado: %v %v", in, err)
	}
	if code, o, _ := f.send("DELETE", member, bot, ""); code != 204 {
		t.Errorf("retirar la suya: %d %v", code, o)
	}
	// Una persona que solo quiere pedirlo usa ask; sin él, suma.
	if code, o, _ := f.send("PUT", member+"?ask=true", mine, ""); code != 202 {
		t.Errorf("ask: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", "/api/v1/orgs/acme/teams/revisores/join-requests/beto", mine, `{"accept":true}`); code != 204 {
		t.Errorf("la persona acepta: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", member, bot, ""); code != 403 {
		t.Errorf("un agente quita lo que no pidió: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", "/api/v1/orgs/acme/teams/revisores", mine, ""); code != 204 {
		t.Errorf("borrar: %d %v", code, o)
	}
}

// teamAsks lee la lista de peticiones de un equipo, venga suelta o paginada.
func (f *fixture) teamAsks(path, token string) []any {
	req := httptest.NewRequest("GET", path, nil)
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	var list []any
	if json.Unmarshal(w.Body.Bytes(), &list) != nil {
		var page struct {
			Data []any `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &page)
		list = page.Data
	}
	return list
}

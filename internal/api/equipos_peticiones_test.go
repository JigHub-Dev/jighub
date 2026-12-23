package api_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["POST /api/v1/orgs/{org}/teams/{team}/join-requests/{handle}"] = struct{ api, web string }{"org.teams", "org.teams.manage o mantener el equipo"}
}

// Contestar pide la marca; un agente no acepta a quien responde por él, y de otra organización no se ve nada.
func TestContestarPeticionesDeEquipo(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.h = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	team, err := f.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: f.org.ID, Slug: "revisores", Name: "Revisores"})
	if err != nil {
		t.Fatal(err)
	}
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: carla.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := f.acc.RequestTeamJoin(ctx, f.caller(carla), f.org, team.ID); err != nil {
		t.Fatal(err)
	}
	bot, err := f.acc.CreateAgent(ctx, f.caller(carla), accounts.AgentInput{Handle: "claude-carla"})
	if err != nil {
		t.Fatal(err)
	}
	// El aviso sale de la misma función que el de la web (accounts.OnTeamAnswered): a quien pidió, y una vez.
	var told []accounts.TeamAnswer
	f.acc.OnTeamAnswered = func(_ context.Context, n accounts.TeamAnswer) { told = append(told, n) }
	const path = "/api/v1/orgs/acme/teams/revisores/join-requests"
	for name, token := range map[string]string{
		"de fuera":   f.token(t, bot, carla, authz.OrgRead),
		"sin marcar": f.token(t, f.ana, f.ana, authz.OrgRead),
	} {
		if code, _, _ := f.send("GET", path, token, ""); code != 403 && code != 404 {
			t.Errorf("%s ve: %d", name, code)
		}
		if code, _, _ := f.send("POST", path+"/carla", token, `{"accept":true}`); code != 403 && code != 404 {
			t.Errorf("%s acepta: %d", name, code)
		}
	}
	mine := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgTeams)
	if list := f.teamAsks(path, mine); len(list) != 1 {
		t.Fatalf("lista: %v", list)
	}
	if code, o, _ := f.send("POST", path+"/carla", mine, `{}`); code != 400 {
		t.Errorf("sin accept: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", path+"/carla", mine, `{"accept":true}`); code != 204 {
		t.Errorf("aceptar: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", path+"/carla", mine, `{"accept":false}`); code != 404 {
		t.Errorf("ya contestada: %d %v", code, o)
	}
	if len(told) != 1 || told[0].To.ID != carla.ID || told[0].By.ID != f.ana.ID || !told[0].Accept || told[0].Team.ID != team.ID {
		t.Errorf("aviso de la respuesta: %+v", told)
	}
}

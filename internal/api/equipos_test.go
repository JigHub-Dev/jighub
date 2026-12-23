package api_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestLosEquiposSoloLosVeQuienPuedeVerLaOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	team, err := f.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: f.org.ID, Slug: "revisores", Name: "Revisores"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: team.ID, OrgID: f.org.ID, UserID: f.ana.ID}); err != nil {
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

	const list, one = "/api/v1/orgs/acme/teams", "/api/v1/orgs/acme/teams/revisores"
	// El agente de una miembro no es de la organización por serlo ella: hasta que se le da un rol, no ve nada.
	bot := f.token(t, f.bot, f.ana, authz.OrgRead)
	for _, path := range []string{list, one} {
		if code, o, _, _ := f.get(path, bot); code != 404 {
			t.Errorf("agente sin rol en la organización en %s: %d %v", path, code, o)
		}
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}

	sinPermiso := f.token(t, f.bot, f.ana, authz.ProjectRead)
	deFuera := f.token(t, ajeno, carla, authz.OrgRead)
	for _, path := range []string{list, one} {
		for que, token := range map[string]string{"sin org.read": sinPermiso, "agente de alguien de fuera": deFuera} {
			if code, o, _, _ := f.get(path, token); code != 404 {
				t.Errorf("%s en %s: %d %v", que, path, code, o)
			}
		}
	}

	if code, o, arr, _ := f.get(list, bot); code != 200 || len(arr) != 1 || slugs(arr, "slug")[0] != "revisores" {
		t.Fatalf("lista: %d %v", code, o)
	}
	code, o, _, _ := f.get(one, bot)
	if people, _ := o["people"].([]any); code != 200 || len(people) != 1 || slugs(people, "handle")[0] != "ana" {
		t.Fatalf("equipo: %d %v", code, o)
	}
}

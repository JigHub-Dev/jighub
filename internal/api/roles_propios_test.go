package api_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Los roles propios solo los ve quien puede ver la organización, y la API no los crea ni los pone.
func TestLosRolesPropiosSoloLosVeQuienEsDeLaOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.q.CreateCustomRole(ctx, store.CreateCustomRoleParams{OrgID: f.org.ID, Name: "Revisor", BaseRole: "reader", Permissions: []string{"project.approve"}}); err != nil {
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
	const list = "/api/v1/orgs/acme/roles"
	// El agente de una miembro no es de la organización por serlo ella: hasta que se le da un rol, no ve nada.
	bot := f.token(t, f.bot, f.ana, authz.OrgRead)
	if code, o, _, _ := f.get(list, bot); code != 404 {
		t.Errorf("agente sin rol en la organización: %d %v", code, o)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	sinPermiso := f.token(t, f.bot, f.ana, authz.ProjectRead)
	deFuera := f.token(t, ajeno, carla, authz.OrgRead)
	for que, token := range map[string]string{"sin org.read": sinPermiso, "agente de alguien de fuera": deFuera} {
		if code, o, _, _ := f.get(list, token); code != 404 {
			t.Errorf("%s: %d %v", que, code, o)
		}
	}
	if code, o, arr, _ := f.get(list, bot); code != 200 || len(arr) != 1 || slugs(arr, "name")[0] != "Revisor" {
		t.Fatalf("lista: %d %v", code, o)
	}
}

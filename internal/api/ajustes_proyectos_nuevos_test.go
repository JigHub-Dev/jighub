package api_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

func TestAjustesDeProyectosNuevosPorAPI(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	const path = "/api/v1/orgs/acme/new-projects"

	carla, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: carla.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	owner := f.token(t, carla, carla, authz.OrgRead)

	code, obj, _ := f.send("GET", path, owner, "")
	if code != 200 || obj["visibility"] != "" || len(obj["labels"].([]any)) != 0 || len(obj["sections_off"].([]any)) != 0 {
		t.Fatalf("sin ajuste: %d %v", code, obj)
	}
	if err := f.acc.SetNewProjectDefaults(context.Background(), f.caller(carla), f.org, accounts.NewProjectDefaults{Visibility: authz.VisPrivate,
		SectionsOff: []secciones.Section{secciones.Discussions}}); err != nil {
		t.Fatal(err)
	}
	code, obj, _ = f.send("GET", path, owner, "")
	if code != 200 || obj["visibility"] != "private" || len(obj["sections_off"].([]any)) != 1 || obj["sections_off"].([]any)[0] != "discussions" {
		t.Fatalf("con ajuste: %d %v", code, obj)
	}

	// Un miembro que no es dueño y el agente de alguien no los leen; no hay forma de cambiarlos.
	if code, obj, _ := f.send("GET", path, f.token(t, f.ana, f.ana, authz.OrgRead), ""); code != 403 {
		t.Fatalf("un miembro: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", path, f.token(t, f.bot, f.ana, authz.OrgRead), ""); code != 403 && code != 404 {
		t.Fatalf("un agente: %d %v", code, obj)
	}
	if code, _, _ := f.send("PATCH", path, owner, `{"sections_off":[]}`); code != 405 {
		t.Fatalf("cambiar: %d", code)
	}
}

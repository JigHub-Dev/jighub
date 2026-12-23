package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un agente que puede cambiar un webhook no puede encender su parte diario (lleva cifras de miembros a un chat); apagarlo, sí.
func TestElParteDiarioNoLoEnciendeUnAgente(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	base := "/api/v1/projects/acme/abierto/webhooks"
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	person := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	code, o, _ := f.send("POST", base, person, `{"name":"chat","url":"https://ejemplo.example.com/g","format":"slack"}`)
	id, _ := o["id"].(string)
	if code != 201 || id == "" {
		t.Fatalf("crear: %d %v", code, o)
	}
	path := base + "/" + id
	if code, o, _ = f.send("PATCH", path, agent, `{"name":"del agente","daily_report":{"hour":9}}`); code != 403 || errCode(o) != "people_only" {
		t.Fatalf("un agente no enciende el parte: %d %v", code, o)
	}
	if code, o, _ = f.send("GET", path, person, ""); code != 200 || o["name"] != "chat" || o["daily_report"] != nil {
		t.Fatalf("no cambia nada: %d %v", code, o)
	}
	if code, o, _ = f.send("PATCH", path, person, `{"daily_report":{"hour":9}}`); code != 200 || o["daily_report"] == nil {
		t.Fatalf("una persona sí: %d %v", code, o)
	}
	if code, o, _ = f.send("PATCH", path, agent, `{"daily_report":{"off":true}}`); code != 200 || o["daily_report"] != nil {
		t.Fatalf("un agente lo apaga: %d %v", code, o)
	}
}

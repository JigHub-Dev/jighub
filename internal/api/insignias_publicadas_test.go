package api_test

import (
	"context"
	"testing"

	"jighub/internal/analysis"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Publicar una insignia y crear su clave es de una persona: un agente que mantiene solo la retira.
func TestInsigniasPublicadasSoloPersonas(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.a.SetTools(api.Tools{Analysis: &analysis.Service{Q: f.q, Pool: f.pool}})
	for _, id := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &id.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings}
	admin := f.token(t, f.ana, f.ana, perms...)
	bot := f.token(t, f.bot, f.ana, perms...)
	url := gateBase + "/badges/publication"
	body := `{"badge":"cobertura","published":true}`
	if code, obj, _ := f.send("PUT", url, bot, body); code != 403 {
		t.Errorf("un agente no publica: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", gateBase+"/badges/key", bot, ""); code != 403 {
		t.Errorf("un agente no crea la clave: %d", code)
	}
	if code, obj, _ := f.send("PUT", url, admin, `{"badge":"version","published":true}`); code != 422 {
		t.Errorf("insignia que no es de estas: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", url, admin, body); code != 200 {
		t.Fatalf("publicar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", gateBase+"/badges/key", admin, ""); code != 201 || obj["key"] == "" {
		t.Errorf("clave: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", url, bot, `{"badge":"cobertura","published":false}`); code != 200 {
		t.Errorf("un agente sí retira: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", gateBase+"/badges/key", admin, ""); code != 204 {
		t.Errorf("anular: %d", code)
	}
}

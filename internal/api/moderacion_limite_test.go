package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Límites y topes por la API: los pone una persona que mantiene. Ni quien no mantiene ni un agente, aunque su token pida lo mismo.
func TestLimitesPorLaAPISonDePersonas(t *testing.T) {
	f := setup(t)
	f.withIssues()
	svc := f.withCommunity()
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	const limit = "/api/v1/projects/acme/abierto/moderation/limit"
	const caps = "/api/v1/projects/acme/abierto/moderation/open-caps"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectSettings)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)

	send := func(what, method, path, tok, body string, want int) map[string]any {
		t.Helper()
		code, obj, _ := f.send(method, path, tok, body)
		if code != want {
			t.Errorf("%s: %d, se esperaba %d: %v", what, code, want, obj)
		}
		return obj
	}
	const day = `{"kind":"miembros","duration":"24h"}`
	send("quien no mantiene", "PUT", limit, beto, day, 403)
	send("un agente", "PUT", limit, bot, day, 403)
	send("un agente quita", "DELETE", limit, bot, "", 403)
	send("sin plazo", "PUT", limit, ana, `{"kind":"miembros"}`, 422)
	send("poner", "PUT", limit, ana, day, 200)
	if _, err := svc.ActiveLimit(ctx, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if obj := send("quitar", "DELETE", limit, ana, "", 200); obj["lifted"] != true {
		t.Errorf("quitar: %v", obj)
	}
	if obj := send("quitar otra vez", "DELETE", limit, ana, "", 200); obj["lifted"] != false {
		t.Errorf("sin límite: %v", obj)
	}

	send("topes, un agente", "PATCH", caps, bot, `{"issues":1}`, 403)
	send("topes, quien no mantiene", "PATCH", caps, beto, `{"issues":1}`, 403)
	send("topes fuera de rango", "PATCH", caps, ana, `{"issues":-1}`, 422)
	send("topes", "PATCH", caps, ana, `{"issues":3,"proposals":2}`, 200)
	if obj := send("cambia solo lo dado", "PATCH", caps, ana, `{"discussions":1}`, 200); obj["issues"] != float64(3) || obj["discussions"] != float64(1) {
		t.Errorf("topes: %v", obj)
	}
}

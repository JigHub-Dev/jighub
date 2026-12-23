package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un agente abre la discusión de una versión solo con project.land en su token y si quien responde por él puede publicar
// (la regla desde @2499; antes pedía project.settings).
func TestAPIDiscusionDeUnaVersionPorUnAgente(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	f.withReleases(t)
	const base = "/api/v1/projects/acme/abierto/releases"
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	f.maintains(t, f.bot, f.pub)
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings}
	bot := f.token(t, f.bot, f.ana, perms...)
	if code, obj, _ := f.send("POST", base, bot, `{"tag":"v1","notes":"Notas.","tx":4,"publish":true}`); code != http.StatusCreated {
		t.Fatalf("publicar: %d %v", code, obj)
	}
	sinPublicar := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, obj, _ := f.send("POST", base+"/v1/discussion", sinPublicar, ""); code != http.StatusForbidden {
		t.Fatalf("sin project.land en el token: %d %v", code, obj)
	}
	responsable := func(role string) {
		t.Helper()
		if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	responsable("reader")
	if code, obj, _ := f.send("POST", base+"/v1/discussion", bot, ""); code != http.StatusForbidden {
		t.Fatalf("sin responsable que pueda: %d %v", code, obj)
	}
	responsable("contributor")
	if code, obj, _ := f.send("POST", base+"/v1/discussion", bot, ""); code != http.StatusCreated {
		t.Fatalf("el agente con permiso: %d %v", code, obj)
	}
}

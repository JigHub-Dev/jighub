package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Los privilegios los lee un miembro, también su agente; los de una organización ajena no se ven y la API no los cambia.
func TestAPIPrivilegiosDeLosMiembros(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for slug, private := range map[string]bool{"otra": true, "abierta": false} {
		if _, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug, Private: private}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.q.UpsertOrgMemberPrivileges(ctx, store.UpsertOrgMemberPrivilegesParams{OrgID: f.org.ID, OwnersCreateProjects: true, MaxVisibility: "internal"}); err != nil {
		t.Fatal(err)
	}
	// «Qué puedo hacer» lo dice como política, no como falta de rol.
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.beto.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	raw := f.token(t, f.beto, f.beto, authz.OrgRead, authz.OrgProjectCreate)
	if code, got, _, _ := f.get("/api/v1/orgs/acme/what-can-i-do", raw); code != 200 || !strings.Contains(fmt.Sprint(got), "org_policy") {
		t.Errorf("qué puedo: %d %v", code, got)
	}
	// Crear proyectos le sale negado, pero los tableros los cambia con el mismo permiso: tiene que decirlo.
	if _, got, _, _ := f.get("/api/v1/orgs/acme/what-can-i-do", raw); !strings.Contains(fmt.Sprint(got), "Cambiar los tableros de la organización") {
		t.Errorf("tableros: %v", got)
	}
	if _, got, _, _ := f.get("/api/v1/orgs/acme/what-can-i-do", f.token(t, f.beto, f.beto, authz.OrgRead)); strings.Contains(fmt.Sprint(got), "Cambiar los tableros") {
		t.Errorf("sin el permiso en el token: %v", got)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{f.token(t, f.beto, f.beto, authz.OrgRead), f.token(t, f.bot, f.ana, authz.OrgRead)} {
		code, got, _, _ := f.get("/api/v1/orgs/acme/member-privileges", tok)
		if code != 200 || got["project_creation"] != "owners" || got["team_creation"] != "maintainers" || got["member_max_visibility"] != "internal" {
			t.Errorf("miembro: %d %v", code, got)
		}
		for _, slug := range []string{"otra", "abierta"} {
			if code, _, _, _ := f.get("/api/v1/orgs/"+slug+"/member-privileges", tok); code != 404 {
				t.Errorf("sin ser de la organización %s: %d", slug, code)
			}
		}
		if code, _, _ := f.send("PATCH", "/api/v1/orgs/acme/member-privileges", tok, `{"project_creation":"maintainers"}`); code != 404 && code != 405 {
			t.Errorf("cambiarlos por la API: %d", code)
		}
	}
}

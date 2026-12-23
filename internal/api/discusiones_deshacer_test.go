package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Deshacer la conversión de un issue en discusión: lo hace quien mantiene; no se pierde la discusión ni el enlace.
func TestAPIDeshacerConversionDeIssue(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	sinRol := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	issue := "/api/v1/projects/acme/abierto/issues/1"

	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", maint, `{"title":"Un issue"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", issue+"/convert", maint, ""); code != 409 {
		t.Fatalf("sin convertir no hay qué deshacer: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", issue+"/convert", maint, `{"category":"ideas"}`); code != 201 {
		t.Fatalf("convertir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", issue+"/convert", sinRol, ""); code != 403 {
		t.Fatalf("el agente sin responsable que mantenga no deshace: %d %v", code, obj)
	}
	code, obj, _ := f.send("DELETE", issue+"/convert", maint, "")
	if code != 200 || obj["discussion"] != float64(1) || obj["reopened"] != true {
		t.Fatalf("deshacer: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", issue, maint, ""); code != 200 || obj["state"] != "open" {
		t.Fatalf("el issue queda abierto: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/discussions/1", maint, ""); code != 200 {
		t.Fatalf("la discusión sigue: %d %v", code, obj)
	}
}

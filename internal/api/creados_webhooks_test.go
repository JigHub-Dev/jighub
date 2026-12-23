package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Crear un webhook y reportar un check devuelven además la página web donde se ven.
func TestWebhookYCheckDevuelvenSuPagina(t *testing.T) {
	f := setup(t)
	f.withChecks(t)
	f.seedTrunk(t, f.pub, 1)
	base := "/api/v1/projects/acme/abierto"
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectSettings, authz.ProjectLand)

	code, o, _ := f.send("POST", base+"/changes/1/checks", tok, `{"name":"ci","state":"success","url":"https://ci.example.com/1"}`)
	if web, _ := o["web_url"].(string); code != 200 || !strings.HasSuffix(web, "/acme/abierto/cambio/1") || o["url"] != "https://ci.example.com/1" {
		t.Fatalf("check: %d %v", code, o)
	}
	code, o, _ = f.send("POST", base+"/webhooks", tok, `{"name":"w","url":"https://ejemplo.example.com/g","events":["check.reported"]}`)
	id, _ := o["id"].(string)
	if web, _ := o["web_url"].(string); code != 201 || id == "" || !strings.HasSuffix(web, "/acme/abierto/ajustes/webhooks/"+id) {
		t.Fatalf("webhook: %d %v", code, o)
	}
}
